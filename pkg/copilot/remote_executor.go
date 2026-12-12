package copilot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ErrRemoteBuildTimeout 是沙箱侧报告 timed_out 时的哨兵。
var ErrRemoteBuildTimeout = errors.New("copilot: build sandbox timed out")

// RemoteBuildExecutor 把 `go build` 派发到独立的构建沙箱容器（C3 阶段 4）。
//
// 为什么换容器而不是把 Go 工具链装进 ai-service：本进程持有 DB 口令与 LLM key，
// 工具链镜像体积大、攻击面也大；沙箱容器无出网、只读根、非 root、只挂作业卷。
//
// 接口形状没变（Run/IsTimeout）：copilot 的调用点与失败语义都不动。沙箱与
// ai-service 共享同一个作业卷（TMPDIR 指向它），所以 workingDir 在两边同路径
// 可见——这是本协议成立的前提，装配时必须保证。
type RemoteBuildExecutor struct {
	URL        string
	HTTPClient *http.Client
}

// NewRemoteBuildExecutor 构造远端执行器；空 URL 由调用方视为「未配置」。
func NewRemoteBuildExecutor(url string) *RemoteBuildExecutor {
	return &RemoteBuildExecutor{
		URL:        strings.TrimRight(url, "/"),
		HTTPClient: &http.Client{Timeout: 60 * time.Second},
	}
}

type sandboxExecRequest struct {
	Argv []string `json:"argv"`
	Dir  string   `json:"dir"`
	Env  []string `json:"env,omitempty"`
}

type sandboxExecResponse struct {
	ExitCode int    `json:"exit_code"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	TimedOut bool   `json:"timed_out"`
}

// Run 实现 BuildExecutor。
func (e *RemoteBuildExecutor) Run(ctx context.Context, name string, args []string, workingDir string, env []string) (*bytes.Buffer, *bytes.Buffer, error) {
	if e.URL == "" {
		return nil, nil, errors.New("copilot: build sandbox URL is empty")
	}
	payload, err := json.Marshal(sandboxExecRequest{
		Argv: append([]string{name}, args...),
		Dir:  workingDir,
		Env:  env,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("copilot: encode sandbox request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.URL+"/v1/exec", bytes.NewReader(payload))
	if err != nil {
		return nil, nil, fmt.Errorf("copilot: build sandbox request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	client := e.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("copilot: build sandbox unreachable: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, nil, fmt.Errorf("copilot: read sandbox response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("copilot: build sandbox rejected the job: HTTP %d: %s",
			resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var body sandboxExecResponse
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, nil, fmt.Errorf("copilot: decode sandbox response: %w", err)
	}
	stdout := bytes.NewBufferString(body.Stdout)
	stderr := bytes.NewBufferString(body.Stderr)
	switch {
	case body.TimedOut:
		return stdout, stderr, ErrRemoteBuildTimeout
	case body.ExitCode != 0:
		return stdout, stderr, fmt.Errorf("copilot: remote build exited with code %d", body.ExitCode)
	default:
		return stdout, stderr, nil
	}
}

// IsTimeout 实现 BuildExecutor。
func (e *RemoteBuildExecutor) IsTimeout(err error) bool {
	return errors.Is(err, ErrRemoteBuildTimeout)
}
