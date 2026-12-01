package tools

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newSchemaRegistry 构造一个只含一个 Tool 的注册表：Tool 的 schema 由调用方
// 指定，Execute 恒成功并返回 "ok"。判据靠 execCalls 证明「拒绝发生在执行前」。
func newSchemaRegistry(t *testing.T, params []Parameter) (*Registry, *fakeTool) {
	t.Helper()
	tool := newFakeTool("probe.run")
	tool.params = params
	tool.execResult = "ok"
	reg := NewRegistry()
	require.NoError(t, reg.Register(tool))
	return reg, tool
}

// TestSchemaValidation 是 E-V39-2 的判据：入参不合契约就**不执行**，并且
// 错误能说出是哪一字段、期望什么、收到什么。
func TestSchemaValidation(t *testing.T) {
	t.Run("合法入参照常执行", func(t *testing.T) {
		reg, tool := newSchemaRegistry(t, []Parameter{
			{Name: "symbol", Type: "string", Required: true},
			{Name: "limit", Type: "int", Required: false},
		})
		got, err := reg.Execute(context.Background(), "probe.run", map[string]interface{}{
			"symbol": "600519",
			"limit":  float64(20), // HTTP/JSON 解码后的形状
		})
		require.NoError(t, err)
		assert.Equal(t, "ok", got)
		assert.Equal(t, 1, tool.callCount())
	})

	t.Run("缺必填字段点名该字段与期望类型", func(t *testing.T) {
		reg, tool := newSchemaRegistry(t, []Parameter{
			{Name: "symbol", Type: "string", Required: true},
		})
		_, err := reg.Execute(context.Background(), "probe.run", map[string]interface{}{})

		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrInvalidArgs), "schema 违规必须可归类为 ErrInvalidArgs")
		assert.Contains(t, err.Error(), `"symbol"`)
		assert.Contains(t, err.Error(), "string")
		assert.Contains(t, err.Error(), "缺少必填字段")
		assert.Equal(t, 0, tool.callCount(), "非法入参不得落到 Execute")

		var v *SchemaViolation
		require.True(t, errors.As(err, &v))
		assert.Equal(t, violationMissing, v.Reason)
		assert.Equal(t, "symbol", v.Field)
		assert.Equal(t, "string", v.Expected)
	})

	t.Run("必填字段为 null 等同缺失", func(t *testing.T) {
		reg, tool := newSchemaRegistry(t, []Parameter{
			{Name: "symbol", Type: "string", Required: true},
		})
		_, err := reg.Execute(context.Background(), "probe.run", map[string]interface{}{"symbol": nil})

		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrInvalidArgs))
		assert.Contains(t, err.Error(), `"symbol"`)
		assert.Equal(t, 0, tool.callCount())
	})

	t.Run("类型不符同时说出期望与收到", func(t *testing.T) {
		reg, tool := newSchemaRegistry(t, []Parameter{
			{Name: "symbol", Type: "string", Required: true},
		})
		_, err := reg.Execute(context.Background(), "probe.run", map[string]interface{}{"symbol": 42.0})

		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrInvalidArgs))
		assert.Contains(t, err.Error(), `"symbol"`)
		assert.Contains(t, err.Error(), "期望 string")
		assert.Contains(t, err.Error(), "number(float64)")
		assert.Equal(t, 0, tool.callCount())

		var v *SchemaViolation
		require.True(t, errors.As(err, &v))
		assert.Equal(t, violationType, v.Reason)
		assert.Equal(t, "string", v.Expected)
		assert.Equal(t, "number(float64)", v.Got)
	})

	t.Run("int 接受 JSON 的 float64 但拒绝小数", func(t *testing.T) {
		reg, tool := newSchemaRegistry(t, []Parameter{
			{Name: "n", Type: "int", Required: true},
		})
		_, err := reg.Execute(context.Background(), "probe.run", map[string]interface{}{"n": float64(20)})
		require.NoError(t, err)
		assert.Equal(t, 1, tool.callCount())

		_, err = reg.Execute(context.Background(), "probe.run", map[string]interface{}{"n": 20.5})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrInvalidArgs))
		assert.Contains(t, err.Error(), "期望 int")
		assert.Equal(t, 1, tool.callCount(), "小数不是 int，不得执行")
	})

	t.Run("float 接受进程内 int", func(t *testing.T) {
		reg, _ := newSchemaRegistry(t, []Parameter{
			{Name: "ratio", Type: "float", Required: true},
		})
		_, err := reg.Execute(context.Background(), "probe.run", map[string]interface{}{"ratio": 1})
		require.NoError(t, err)
	})

	t.Run("[]string 接受 JSON 数组并拒绝非字符串元素", func(t *testing.T) {
		reg, _ := newSchemaRegistry(t, []Parameter{
			{Name: "symbols", Type: "[]string", Required: true},
		})
		_, err := reg.Execute(context.Background(), "probe.run", map[string]interface{}{
			"symbols": []interface{}{"600519", "000001"},
		})
		require.NoError(t, err)

		_, err = reg.Execute(context.Background(), "probe.run", map[string]interface{}{
			"symbols": []interface{}{"600519", 1.0},
		})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrInvalidArgs))
		assert.Contains(t, err.Error(), "期望 []string")
	})

	t.Run("未知字段拒绝并列出允许的字段", func(t *testing.T) {
		reg, tool := newSchemaRegistry(t, []Parameter{
			{Name: "symbol", Type: "string", Required: true},
			{Name: "window", Type: "int", Required: false},
		})
		_, err := reg.Execute(context.Background(), "probe.run", map[string]interface{}{
			"symbol": "600519",
			"verbos": true, // 拼错的字段不能被静默忽略
		})

		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrInvalidArgs))
		assert.Contains(t, err.Error(), `"verbos"`)
		assert.Contains(t, err.Error(), "symbol, window")
		assert.Equal(t, 0, tool.callCount())

		var v *SchemaViolation
		require.True(t, errors.As(err, &v))
		assert.Equal(t, violationUnknown, v.Reason)
		assert.Equal(t, "verbos", v.Field)
	})

	t.Run("没有契约的 Tool 不接受任何入参", func(t *testing.T) {
		reg, tool := newSchemaRegistry(t, nil)
		_, err := reg.Execute(context.Background(), "probe.run", map[string]interface{}{"x": "y"})

		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrInvalidArgs))
		assert.Contains(t, err.Error(), "无")
		assert.Equal(t, 0, tool.callCount())
	})

	t.Run("Tool 声明了未知类型则拒绝而不是放行", func(t *testing.T) {
		reg, tool := newSchemaRegistry(t, []Parameter{
			{Name: "nested", Type: "object", Required: true},
		})
		_, err := reg.Execute(context.Background(), "probe.run", map[string]interface{}{
			"nested": map[string]interface{}{"a": "b"},
		})

		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrInvalidArgs))
		assert.Contains(t, err.Error(), "不支持的 schema 类型")
		assert.Equal(t, 0, tool.callCount())

		var v *SchemaViolation
		require.True(t, errors.As(err, &v))
		assert.Equal(t, violationSchema, v.Reason)
	})
}
