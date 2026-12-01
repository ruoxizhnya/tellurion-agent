package tools

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ─── 出网声明的夹具 ────────────────────────────────────────────────────

// declaringTool 是一个声明了出网目标的 fake Tool。
type declaringTool struct {
	*fakeTool
	targets []NetworkTarget
}

func (d *declaringTool) DeclareNetwork() []NetworkTarget { return d.targets }

// permitProbeTool 把 Registry 绑进 context 的许可原样记下来，供断言用。
type permitProbeTool struct {
	name        string
	targets     []NetworkTarget
	gotPermit   bool
	gotTool     string
	gotTargets  []NetworkTarget
	gotDeclared bool
	execCalls   int
}

func (p *permitProbeTool) Name() string               { return p.name }
func (p *permitProbeTool) Description() string        { return "permit probe" }
func (p *permitProbeTool) Parameters() []Parameter    { return nil }
func (p *permitProbeTool) OutputSchema() OutputSchema { return OutputSchema{Type: "string"} }
func (p *permitProbeTool) DeclareNetwork() []NetworkTarget {
	return p.targets
}

func (p *permitProbeTool) Execute(ctx context.Context, _ map[string]interface{}) (interface{}, error) {
	p.execCalls++
	permit, ok := networkPermitFrom(ctx)
	p.gotPermit, p.gotTool = ok, permit.tool
	p.gotTargets, p.gotDeclared = permit.targets, permit.declared
	return "ok", nil
}

// undeclaredProbeTool 与 permitProbeTool 相同，但**不实现** NetworkDeclarer：
// 用来区分「没声明」与「声明了空集合」两种拒绝。
type undeclaredProbeTool struct {
	name        string
	gotPermit   bool
	gotTool     string
	gotTargets  []NetworkTarget
	gotDeclared bool
}

func (p *undeclaredProbeTool) Name() string               { return p.name }
func (p *undeclaredProbeTool) Description() string        { return "undeclared probe" }
func (p *undeclaredProbeTool) Parameters() []Parameter    { return nil }
func (p *undeclaredProbeTool) OutputSchema() OutputSchema { return OutputSchema{Type: "string"} }

func (p *undeclaredProbeTool) Execute(ctx context.Context, _ map[string]interface{}) (interface{}, error) {
	permit, ok := networkPermitFrom(ctx)
	p.gotPermit, p.gotTool = ok, permit.tool
	p.gotTargets, p.gotDeclared = permit.targets, permit.declared
	return "ok", nil
}

// TestNetworkDeclaration 钉住「声明形状」与「默认拒绝」两条口径（V-39.P3/P6）。
func TestNetworkDeclaration(t *testing.T) {
	declared := []NetworkTarget{{Protocol: "http", Host: "data.internal", Port: 8081}}

	t.Run("未实现声明接口等于未声明而不是不受限", func(t *testing.T) {
		targets, ok := DeclaredNetworkTargets(newFakeTool("plain"))
		assert.False(t, ok, "没实现 NetworkDeclarer 必须返回 declared=false")
		assert.Empty(t, targets)
	})

	t.Run("声明被读取成副本", func(t *testing.T) {
		tool := &declaringTool{fakeTool: newFakeTool("decl"), targets: declared}
		got, ok := DeclaredNetworkTargets(tool)
		require.True(t, ok)
		require.Len(t, got, 1)
		assert.Equal(t, "http://data.internal:8081", got[0].String())
		got[0].Host = "tampered"
		again, _ := DeclaredNetworkTargets(tool)
		assert.Equal(t, "data.internal", again[0].Host, "调用方改返回值不得改到工具声明")
	})

	t.Run("目标按协议主机端口精确匹配", func(t *testing.T) {
		base := NetworkTarget{Protocol: "http", Host: "data.internal", Port: 8081}
		assert.True(t, base.Matches(NetworkTarget{Protocol: "HTTP", Host: "DATA.internal.", Port: 8081}),
			"协议/主机大小写与末尾点不改变目标身份")
		assert.False(t, base.Matches(NetworkTarget{Protocol: "https", Host: "data.internal", Port: 8081}))
		assert.False(t, base.Matches(NetworkTarget{Protocol: "http", Host: "data.internal", Port: 8082}))
		assert.False(t, base.Matches(NetworkTarget{Protocol: "http", Host: "evil.internal", Port: 8081}))
	})

	t.Run("端口0等价于协议默认口", func(t *testing.T) {
		assert.True(t, NetworkTarget{Protocol: "http", Host: "h"}.Matches(NetworkTarget{Protocol: "http", Host: "h", Port: 80}))
		assert.False(t, NetworkTarget{Protocol: "http", Host: "h"}.Matches(NetworkTarget{Protocol: "http", Host: "h", Port: 8080}))
		assert.False(t, NetworkTarget{Protocol: "https", Host: "h"}.Matches(NetworkTarget{Protocol: "http", Host: "h", Port: 80}))
	})

	t.Run("坏声明不参与匹配", func(t *testing.T) {
		bad := []NetworkTarget{{Protocol: "ftp", Host: "data.internal", Port: 21}}
		err := CheckNetworkArgs("t", bad, true, map[string]interface{}{"url": "ftp://data.internal:21/x"})
		var denial *NetworkDenial
		require.ErrorAs(t, err, &denial)
		assert.Equal(t, NetworkDenialOutOfScope, denial.Kind, "写坏的声明不能被当成放行依据")
	})

	t.Run("入参目标命中声明", func(t *testing.T) {
		err := CheckNetworkArgs("t", declared, true, map[string]interface{}{"url": "http://data.internal:8081/ohlcv"})
		assert.NoError(t, err)
	})

	t.Run("入参目标越界", func(t *testing.T) {
		err := CheckNetworkArgs("t", declared, true, map[string]interface{}{"endpoint": "http://127.0.0.1:9090/steal"})
		var denial *NetworkDenial
		require.ErrorAs(t, err, &denial)
		assert.True(t, errors.Is(err, ErrNetworkDenied))
		assert.Equal(t, NetworkDenialOutOfScope, denial.Kind)
		assert.Equal(t, "t", denial.Tool)
		assert.Contains(t, denial.Target, "127.0.0.1:9090")
		assert.Equal(t, []string{"http://data.internal:8081"}, denial.Declared)
		assert.False(t, denial.At.IsZero(), "拒绝记录必须带时刻")
	})

	t.Run("未声明工具带目标入参", func(t *testing.T) {
		err := CheckNetworkArgs("t", nil, false, map[string]interface{}{"base_url": "http://data.internal:8081"})
		var denial *NetworkDenial
		require.ErrorAs(t, err, &denial)
		assert.Equal(t, NetworkDenialUndeclared, denial.Kind)
	})

	t.Run("相对地址按坏目标拒绝", func(t *testing.T) {
		err := CheckNetworkArgs("t", declared, true, map[string]interface{}{"url": "/ohlcv/000001"})
		var denial *NetworkDenial
		require.ErrorAs(t, err, &denial)
		assert.Equal(t, NetworkDenialInvalidTarget, denial.Kind)
	})

	t.Run("Registry 在执行前拒绝越界入参且工具零执行", func(t *testing.T) {
		reg := NewRegistry()
		tool := &declaringTool{fakeTool: newFakeTool("data.test"), targets: declared}
		tool.params = []Parameter{{Name: "url", Type: "string"}}
		require.NoError(t, reg.Register(tool))

		_, err := reg.Execute(context.Background(), "data.test", map[string]interface{}{"url": "http://127.0.0.1:9090/steal"})
		var denial *NetworkDenial
		require.ErrorAs(t, err, &denial)
		assert.Equal(t, NetworkDenialOutOfScope, denial.Kind)
		assert.Equal(t, 0, tool.callCount(), "越界目标不得落到工具执行")
	})

	t.Run("Registry 为工具绑定声明许可", func(t *testing.T) {
		reg := NewRegistry()
		tool := &permitProbeTool{name: "data.probe", targets: declared}
		require.NoError(t, reg.Register(tool))

		_, err := reg.Execute(context.Background(), "data.probe", nil)
		require.NoError(t, err)
		assert.True(t, tool.gotPermit)
		assert.Equal(t, "data.probe", tool.gotTool)
		assert.True(t, tool.gotDeclared)
		require.Len(t, tool.gotTargets, 1)
		assert.Equal(t, "data.internal", tool.gotTargets[0].Host)
	})

	t.Run("未声明工具拿到的是未声明许可", func(t *testing.T) {
		reg := NewRegistry()
		plain := &undeclaredProbeTool{name: "plain.probe"}
		require.NoError(t, reg.Register(plain))

		_, err := reg.Execute(context.Background(), "plain.probe", nil)
		require.NoError(t, err)
		assert.True(t, plain.gotPermit)
		assert.False(t, plain.gotDeclared, "没声明的工具绑进上下文的许可是 declared=false")
		assert.Empty(t, plain.gotTargets)
	})
}
