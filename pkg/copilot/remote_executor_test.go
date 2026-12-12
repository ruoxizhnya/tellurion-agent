package copilot

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 沙箱协议的客户端一侧：argv 透传、退出码映射、超时哨兵。
func TestRemoteBuildExecutor_ForwardsAndMapsExit(t *testing.T) {
	var got sandboxExecRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/exec" {
			t.Fatalf("path = %s, want /v1/exec", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"exit_code":1,"stdout":"out","stderr":"boom"}`))
	}))
	defer srv.Close()

	exec := NewRemoteBuildExecutor(srv.URL)
	stdout, stderr, err := exec.Run(context.Background(), "go",
		[]string{"build", "-o", "/work/tmp/x", "/work/tmp/x/main.go"},
		"/work/tmp/x", []string{"GOOS=wasip1"})
	if err == nil || !strings.Contains(err.Error(), "code 1") {
		t.Fatalf("err = %v, want a non-zero exit error", err)
	}
	if exec.IsTimeout(err) {
		t.Fatal("a non-zero exit must not be classified as a timeout")
	}
	if got.Argv[0] != "go" || got.Argv[1] != "build" || got.Dir != "/work/tmp/x" {
		t.Fatalf("sandbox request = %+v", got)
	}
	if stdout.String() != "out" || stderr.String() != "boom" {
		t.Fatalf("buffers = %q / %q", stdout.String(), stderr.String())
	}
}

func TestRemoteBuildExecutor_TimeoutIsClassified(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"timed_out":true,"stderr":"killed"}`))
	}))
	defer srv.Close()

	exec := NewRemoteBuildExecutor(srv.URL)
	_, _, err := exec.Run(context.Background(), "go", []string{"build", "."}, "/work/x", nil)
	if !errors.Is(err, ErrRemoteBuildTimeout) || !exec.IsTimeout(err) {
		t.Fatalf("err = %v, want ErrRemoteBuildTimeout", err)
	}
}

func TestRemoteBuildExecutor_EmptyURLFailsClosed(t *testing.T) {
	exec := NewRemoteBuildExecutor("")
	if _, _, err := exec.Run(context.Background(), "go", []string{"build", "."}, "/work/x", nil); err == nil {
		t.Fatal("empty sandbox URL must fail, not silently skip the build")
	}
}
