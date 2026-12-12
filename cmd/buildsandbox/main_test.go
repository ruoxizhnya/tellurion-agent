package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 沙箱的白名单是它全部的信任边界：这里逐条钉住「什么会被拒」。
func TestValidate_Whitelist(t *testing.T) {
	root := t.TempDir()
	jobDir := filepath.Join(root, "job1")
	if err := os.MkdirAll(jobDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	s := &server{root: root, timeout: 30 * time.Second}
	src := filepath.Join(jobDir, "main.go")
	out := filepath.Join(jobDir, "strategy_v0")

	ok := execRequest{
		Argv: []string{"go", "build", "-o", out, src},
		Dir:  jobDir,
		Env:  []string{"GOOS=wasip1", "GOARCH=wasm"},
	}
	if _, _, err := s.validate(ok); err != nil {
		t.Fatalf("valid job rejected: %v", err)
	}

	cases := map[string]execRequest{
		"not go build": {Argv: []string{"sh", "-c", "id"}, Dir: jobDir},
		"go run":       {Argv: []string{"go", "run", "."}, Dir: jobDir},
		"short argv":   {Argv: []string{"go", "build"}, Dir: jobDir},
		"dir outside":  {Argv: []string{"go", "build", "."}, Dir: filepath.Dir(root)},
		"abs path outside root": {
			Argv: []string{"go", "build", "-o", "/etc/passwd"}, Dir: jobDir,
		},
		"toolexec": {
			Argv: []string{"go", "build", "-toolexec=/bin/sh", "."}, Dir: jobDir,
		},
		"exec flag": {
			Argv: []string{"go", "build", "-exec=/bin/sh", "."}, Dir: jobDir,
		},
		"env not allowed": {
			Argv: []string{"go", "build", "."}, Dir: jobDir, Env: []string{"AWS_SECRET_ACCESS_KEY=x"},
		},
		"env without equals": {
			Argv: []string{"go", "build", "."}, Dir: jobDir, Env: []string{"GOOS"},
		},
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := s.validate(req); err == nil {
				t.Fatalf("job was accepted but must be rejected: %+v", req)
			}
		})
	}
}

// TestValidate_DropsBaseEnvKeys：调用方带 PATH/HOME/TMPDIR 不报错也不生效——
// 工具链位置由沙箱镜像决定（2026-12-12 真栈 `go: exec: line 6: go: not found`
// 的回归护栏）。
func TestValidate_DropsBaseEnvKeys(t *testing.T) {
	root := t.TempDir()
	jobDir := filepath.Join(root, "job1")
	if err := os.MkdirAll(jobDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	s := &server{root: root, timeout: 30 * time.Second}
	req := execRequest{
		Argv: []string{"go", "build", "-o", filepath.Join(jobDir, "out"), filepath.Join(jobDir, "main.go")},
		Dir:  jobDir,
		Env:  []string{"PATH=/nowhere/bin", "HOME=/nowhere", "TMPDIR=/nowhere", "GOOS=wasip1"},
	}
	_, env, err := s.validate(req)
	if err != nil {
		t.Fatalf("request carrying base env keys must be accepted: %v", err)
	}
	for _, kv := range env {
		for _, base := range []string{"PATH=", "HOME=", "TMPDIR="} {
			if strings.HasPrefix(kv, base) {
				t.Fatalf("%s must be dropped, caller's value leaked: %q", base, kv)
			}
		}
	}
	child := append(s.baseEnv(), env...)
	if !strings.Contains(strings.Join(child, "\n"), "PATH="+os.Getenv("PATH")) {
		t.Fatalf("child env must carry the sandbox PATH, got %q", child)
	}
}

func TestValidate_MissingDir(t *testing.T) {
	root := t.TempDir()
	s := &server{root: root, timeout: 30 * time.Second}
	req := execRequest{
		Argv: []string{"go", "build", "."},
		Dir:  filepath.Join(root, "does-not-exist"),
	}
	if _, _, err := s.validate(req); err == nil {
		t.Fatal("missing job dir must be rejected")
	}
}
