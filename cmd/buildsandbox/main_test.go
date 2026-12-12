package main

import (
	"os"
	"path/filepath"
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
