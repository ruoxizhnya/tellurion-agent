// Package main 是 Copilot 的独立构建沙箱（CORE-AI-GEN-WASM-CARRIER 阶段 4）。
//
// 它只做一件事：在受限环境里执行白名单命令 `go build ...`，供 ai-service 的
// Copilot 编译腿调用。为什么单独成容器：ai-service 持有 DB 口令与 LLM key，
// 不应该为了 `go build` 把整条 Go 工具链装进同一个镜像。
//
// 信任边界（部署侧必须同时满足）：
//   - 只接内网（compose 里 internal 网络，无出网）；
//   - 根文件系统只读，唯一可写的是挂进来的作业卷；
//   - 进程非 root（镜像 entrypoint 以 root 做卷属主修正后立即降权）；
//   - 只接受 `go build`，绝对路径必须落在作业根内，危险 flag 一律拒。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ruoxizhnya/tellurion-kit/sandbox/runner"
)

// envAllowlist 是允许从请求透传到子进程的变量名。
//
// Copilot 的 wasm 预检需要 GOOS/GOARCH；GOCACHE/HOME/TMPDIR 是 Go 工具链的
// 可写位置（作业卷内）。其余变量（尤其凭证类）一律不继承。
var envAllowlist = map[string]struct{}{
	"GOOS": {}, "GOARCH": {}, "CGO_ENABLED": {},
	"GOCACHE": {}, "GOMODCACHE": {}, "GOPATH": {}, "GOFLAGS": {},
	"HOME": {}, "TMPDIR": {}, "PATH": {},
}

// deniedBuildFlags 是能让 `go build` 执行任意命令 / 读任意文件的开关。
var deniedBuildFlags = []string{"-toolexec", "-exec", "-overlay"}

// baseEnvKeys 是**沙箱自己说了算**的键：子进程看到的是沙箱镜像的文件系统，
// 调用方容器里的 PATH/HOME/TMPDIR 在这里没有意义。转发调用方的 PATH 会让
// `go` 直接找不到（2026-12-12 真栈：ai-service 的 PATH 没有
// /usr/local/go/bin，构建报 `go: exec: line 6: go: not found`）。
// 请求里带这几个键不报错，一律丢弃，由 baseEnv 用沙箱进程环境重建。
var baseEnvKeys = map[string]struct{}{"PATH": {}, "HOME": {}, "TMPDIR": {}}

type execRequest struct {
	Argv []string `json:"argv"`
	Dir  string   `json:"dir"`
	Env  []string `json:"env,omitempty"`
}

type execResponse struct {
	ExitCode int    `json:"exit_code"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	TimedOut bool   `json:"timed_out"`
}

type server struct {
	root    string
	timeout time.Duration
	runner  *runner.Runner
}

func main() {
	addr := flag.String("addr", "0.0.0.0:8095", "listen address (internal network only)")
	root := flag.String("work-root", "/work", "job root; every dir/absolute path must live under it")
	timeout := flag.Duration("timeout", 30*time.Second, "wall-clock limit per build")
	flag.Parse()

	absRoot, err := filepath.Abs(*root)
	if err != nil {
		log.Fatalf("buildsandbox: resolve work root: %v", err)
	}
	// 卷会遮住镜像里预建的目录：启动时补建 Go 工具链的可写位置，否则
	// `go build` 会在 /work/.tmp（TMPDIR）或 GOCACHE 处报 read-only / not found。
	for _, dir := range []string{
		filepath.Join(absRoot, ".tmp"),
		filepath.Join(absRoot, ".cache", "go-build"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			log.Fatalf("buildsandbox: prepare %s: %v", dir, err)
		}
	}
	s := &server{
		root:    absRoot,
		timeout: *timeout,
		runner: runner.New(
			runner.WithTimeout(*timeout),
			runner.WithLimits(runner.Limits{
				// Go 编译器预留大量虚拟地址空间（arena / mmap），RLIMIT_AS 按虚拟内存
				// 计，1 GiB 会在编译 runtime 时直接 OOM（实测 274 MiB 占用即触发）。
				// 4 GiB 是虚拟地址上限；真实内存由 compose 的 mem_limit 收敛。
				MemoryBytes: 4 << 30,
				CPUSeconds:  25,
				OpenFiles:   256,
			}),
			// 容器内是 POSIX：限额必须真的强制，不接受「静默无上限」。
		),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("/v1/exec", s.handleExec)

	srv := &http.Server{
		Addr:              *addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("buildsandbox: listening on %s root=%s timeout=%s (internal network only; no egress)",
		*addr, absRoot, *timeout)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("buildsandbox: serve: %v", err)
	}
}

func (s *server) handleExec(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req execRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "invalid request: "+err.Error(), http.StatusBadRequest)
		return
	}
	dir, env, err := s.validate(req)
	if err != nil {
		http.Error(w, "rejected: "+err.Error(), http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.timeout)
	defer cancel()
	// baseEnv 在前、调用方白名单 env 在后：基础键已在 validate 里被丢弃，
	// 这里不会出现同名覆盖。
	childEnv := append(s.baseEnv(), env...)
	stdout, stderr, runErr := s.runner.Run(ctx, req.Argv[0], req.Argv[1:], runner.Options{Dir: dir, Env: childEnv})

	resp := execResponse{}
	if stdout != nil {
		resp.Stdout = stdout.String()
	}
	if stderr != nil {
		resp.Stderr = stderr.String()
	}
	switch {
	case errors.Is(runErr, runner.ErrTimeout):
		resp.TimedOut = true
	case runErr != nil:
		resp.ExitCode = 1
		if resp.Stderr == "" {
			resp.Stderr = runErr.Error()
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// validate 执行白名单：只允许 `go build`，路径必须在作业根内，env 只认白名单。
func (s *server) validate(req execRequest) (string, []string, error) {
	if len(req.Argv) < 3 {
		return "", nil, errors.New("argv must be `go build ...`")
	}
	if req.Argv[0] != "go" || req.Argv[1] != "build" {
		return "", nil, fmt.Errorf("only `go build` is allowed, got %q %q", req.Argv[0], req.Argv[1])
	}
	for _, arg := range req.Argv {
		if len(arg) > 4096 || strings.ContainsRune(arg, 0) {
			return "", nil, errors.New("argv contains an invalid argument")
		}
		for _, denied := range deniedBuildFlags {
			if arg == denied || strings.HasPrefix(arg, denied+"=") {
				return "", nil, fmt.Errorf("build flag %s is not allowed", denied)
			}
		}
		if isAbsoluteArg(arg) && !s.underRoot(arg) {
			return "", nil, fmt.Errorf("absolute path %q is outside the job root", arg)
		}
	}

	dir := filepath.Clean(req.Dir)
	if !filepath.IsAbs(dir) || !s.underRoot(dir) {
		return "", nil, fmt.Errorf("dir %q is outside the job root", req.Dir)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", nil, fmt.Errorf("dir %q is not an existing directory", dir)
	}

	var env []string
	for _, kv := range req.Env {
		name, _, ok := strings.Cut(kv, "=")
		if !ok || name == "" {
			return "", nil, errors.New("env must be NAME=VALUE")
		}
		if _, base := baseEnvKeys[name]; base {
			continue // 沙箱自有，见 baseEnvKeys 注释
		}
		if _, allowed := envAllowlist[name]; !allowed {
			return "", nil, fmt.Errorf("env %s is not allowed", name)
		}
		env = append(env, kv)
	}
	return dir, env, nil
}

// baseEnv 用沙箱进程环境重建 PATH/HOME/TMPDIR —— 工具链位置由镜像决定，
// 不由调用方声明。
func (s *server) baseEnv() []string {
	env := make([]string, 0, len(baseEnvKeys))
	for _, k := range []string{"PATH", "HOME", "TMPDIR"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// isAbsoluteArg 判定参数是否是绝对路径。
//
// 不能只用 filepath.IsAbs：容器里是 POSIX（"/work/x" 算绝对），但本仓的测试
// 在 Windows 上跑，而 `/etc/passwd` 在 Windows 语义里不算绝对。两种前缀都算。
func isAbsoluteArg(arg string) bool {
	return filepath.IsAbs(arg) || strings.HasPrefix(arg, "/") || strings.HasPrefix(arg, `\`)
}

func (s *server) underRoot(p string) bool {
	clean := filepath.Clean(p)
	if clean == s.root {
		return true
	}
	return strings.HasPrefix(clean, s.root+string(filepath.Separator))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
