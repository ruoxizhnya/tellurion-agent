package mcp

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCapability 是 E-V39-1 的判据之一：能力模型（工具 / 路径 / 数据域）
// 对越权**一律拒绝**，且拒绝记录能说清「谁、哪一项、允许什么」。
func TestCapability(t *testing.T) {
	// root 用真实临时目录：它天然是绝对路径，跨平台比较语义与生产一致
	// （手工拼 "\\srv\\data" 在 Windows 上会踩到 UNC 语义，测的不是被测代码）。
	root := t.TempDir()
	outsideRoot := filepath.Join(filepath.Dir(root), "outside-root")
	cap := &Capability{
		Name:       "agent-readonly",
		Tools:      []string{"data.ohlcv", "factor.compute"},
		Paths:      []string{root},
		DataScopes: []string{"csi300", "sse"},
	}

	t.Run("白名单内的工具放行", func(t *testing.T) {
		require.NoError(t, cap.CheckTool("data.ohlcv"))
		require.NoError(t, cap.CheckTool("factor.compute"))
	})

	t.Run("工具越权被拒绝且点名允许集合", func(t *testing.T) {
		err := cap.CheckTool("save_factor")

		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrCapabilityDenied), "越权必须可归类为 ErrCapabilityDenied")
		assert.Contains(t, err.Error(), `"save_factor"`)
		assert.Contains(t, err.Error(), "data.ohlcv, factor.compute")
		assert.Contains(t, err.Error(), "已拒绝")

		var denial *Denial
		require.True(t, errors.As(err, &denial))
		assert.Equal(t, "tool", denial.Kind)
		assert.Equal(t, "save_factor", denial.Subject)
		assert.Empty(t, denial.Field)
	})

	t.Run("工具白名单为空则全拒", func(t *testing.T) {
		empty := &Capability{Name: "agent-empty"}
		err := empty.CheckTool("data.ohlcv")
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrCapabilityDenied))
		assert.Contains(t, err.Error(), "无")
	})

	t.Run("白名单内的路径放行", func(t *testing.T) {
		require.NoError(t, cap.CheckPath(root))
		require.NoError(t, cap.CheckPath(filepath.Join(root, "bars", "600519.csv")))
	})

	t.Run("越界路径被拒绝", func(t *testing.T) {
		for _, path := range []string{
			root + "-evil" + string(filepath.Separator) + "x.csv", // 前缀同名但不在目录边界上
			outsideRoot,
			filepath.Join(root, "..", "..", "etc", "passwd"), // 穿越清洗后越界
			filepath.Join("relative", "file.csv"),            // 相对路径一律拒绝
		} {
			err := cap.CheckPath(path)
			require.Error(t, err, "path=%s 应被拒绝", path)
			assert.True(t, errors.Is(err, ErrCapabilityDenied))

			var denial *Denial
			require.True(t, errors.As(err, &denial))
			assert.Equal(t, "path", denial.Kind)
			assert.Equal(t, path, denial.Subject)
		}
	})

	t.Run("路径白名单为空则任意路径拒绝", func(t *testing.T) {
		noPaths := &Capability{Name: "agent-no-paths", Tools: []string{"data.ohlcv"}}
		err := noPaths.CheckPath(root)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrCapabilityDenied))
	})

	t.Run("数据域白名单放行与拒绝", func(t *testing.T) {
		require.NoError(t, cap.CheckDataScope("csi300"))

		err := cap.CheckDataScope("all")
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrCapabilityDenied))
		assert.Contains(t, err.Error(), "csi300, sse")

		var denial *Denial
		require.True(t, errors.As(err, &denial))
		assert.Equal(t, "data_scope", denial.Kind)
		assert.Equal(t, "all", denial.Subject)
	})

	t.Run("入参检查点名字段且拒绝越权", func(t *testing.T) {
		err := cap.CheckArgs(map[string]interface{}{
			"working_dir": outsideRoot,
		})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrCapabilityDenied))

		var denial *Denial
		require.True(t, errors.As(err, &denial))
		assert.Equal(t, "path", denial.Kind)
		assert.Equal(t, "working_dir", denial.Field, "拒绝记录必须点出是哪个入参越权")
		assert.Contains(t, err.Error(), "working_dir")

		scopeErr := cap.CheckArgs(map[string]interface{}{"universe": "all"})
		require.Error(t, scopeErr)
		var scopeDenial *Denial
		require.True(t, errors.As(scopeErr, &scopeDenial))
		assert.Equal(t, "data_scope", scopeDenial.Kind)
		assert.Equal(t, "universe", scopeDenial.Field)
	})

	t.Run("合法入参与无关字段不触发路径/数据域拒绝", func(t *testing.T) {
		require.NoError(t, cap.CheckArgs(map[string]interface{}{
			"file":     filepath.Join(root, "bars.csv"),
			"universe": "csi300",
			"symbol":   "600519.SH",
			"limit":    float64(20),
		}))
		require.NoError(t, cap.CheckArgs(nil))
		// 非字符串的路径入参不在这里猜语义：交给 schema 校验拒绝。
		require.NoError(t, cap.CheckArgs(map[string]interface{}{"path": 42.0}))
	})
}
