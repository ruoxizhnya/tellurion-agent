package ai

// 提示词是 AI 生成物的唯一形状来源（CORE-AI-GEN-WASM-CARRIER C2）。
// 这里钉两件事：形状要素必须在，且**提示词里的模板真的能在 wasip1 下编译** ——
// 后者是「本地门与资产服务编译同一种形状」的最小可执行证据。

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSystemPromptTargetsWasmABIV2(t *testing.T) {
	required := []string{
		"//go:wasmexport initialize",
		"func initialize(paramsPtr int32, paramsLen int32) int32",
		"//go:wasmexport on_bar",
		"func on_bar(t int32) int64",
		"//go:wasmexport finalize",
		"func finalize() int64",
		"//go:wasmimport env get_bar2",
		"//go:wasmimport env get_series_len2",
		"//go:wasmimport env get_date2",
		"//go:wasmimport env get_symbol_count",
		"//go:wasmimport env emit_target2",
		"func main() {}",
		"on_bar/2",
		"w == -1 means \"leave unchanged\"",
	}
	for _, want := range required {
		if !strings.Contains(SystemPrompt, want) {
			t.Errorf("SystemPrompt 缺少 wasm ABI 要素 %q", want)
		}
	}
	if strings.Contains(SystemPrompt, "//go:wasmexport OnBar") {
		t.Error("SystemPrompt 仍用 OnBar 导出名 —— 宿主按 on_bar 调用，制品会「导出存在但找不到」")
	}
	if strings.Contains(SystemPrompt, "tellurion/pkg/strategy") {
		t.Error("SystemPrompt 仍指向 core strategy 形状 —— 编译成 wasm 后该形状不存在")
	}
}

// extractTemplate 从 SystemPrompt 里取出缩进 4 空格的模板代码块。
func extractTemplate(t *testing.T) string {
	t.Helper()
	const start = "## Template (fill in the logic, keep the declarations)"
	i := strings.Index(SystemPrompt, start)
	if i < 0 {
		t.Fatal("SystemPrompt 里找不到模板段")
	}
	rest := SystemPrompt[i+len(start):]
	if j := strings.Index(rest, "Output only the complete Go code"); j >= 0 {
		rest = rest[:j]
	}
	var lines []string
	for _, line := range strings.Split(rest, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if !strings.HasPrefix(line, "    ") {
			continue
		}
		lines = append(lines, strings.TrimPrefix(line, "    "))
	}
	if len(lines) == 0 {
		t.Fatal("模板段没有任何缩进代码")
	}
	return strings.Join(lines, "\n") + "\n"
}

func TestPromptTemplateCompilesForWasip1(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go 工具链不在 PATH 上，跳过 wasip1 编译实证（CI 必须有 Go）")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module prompttemplate\n\ngo 1.26.11\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "strategy.go"), []byte(extractTemplate(t)), 0o644); err != nil {
		t.Fatalf("write strategy.go: %v", err)
	}

	cmd := exec.Command(goBin, "build", "-o", filepath.Join(dir, "strategy.wasm"), ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0",
		"GOCACHE="+filepath.Join(dir, "gocache"),
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("提示词模板在 GOOS=wasip1 GOARCH=wasm 下编译失败：%v\n%s", err, out)
	}
	info, err := os.Stat(filepath.Join(dir, "strategy.wasm"))
	if err != nil || info.Size() == 0 {
		t.Fatalf("编译产物缺失或为空: %v", err)
	}
}
