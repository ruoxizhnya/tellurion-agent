package builtin

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-agent/pkg/ai/client"
	"tellurion-agent/pkg/ai/tools"
)

// TestNetworkTargetsOf 钉住「声明来自依赖的端点」这条链路：
// 客户端报得出目标，工具才声明；报不出就是空声明（运行期全拒）。
func TestNetworkTargetsOf(t *testing.T) {
	factor := client.NewFactorClient("http://factor.internal:8085")
	targets := networkTargetsOf(factor)
	require.Len(t, targets, 1)
	assert.Equal(t, "http://factor.internal:8085", targets[0].String())

	assert.Nil(t, networkTargetsOf(struct{}{}), "依赖报不出目标时必须返回空声明")
	assert.Nil(t, networkTargetsOf(nil))
}

// TestToolDeclareNetwork_FromClients 钉住具体工具把依赖声明折成自己的声明。
func TestToolDeclareNetwork_FromClients(t *testing.T) {
	cases := []struct {
		name string
		tool tools.Tool
		want string
	}{
		{"factor.compute", NewFactorComputeTool(client.NewFactorClient("http://factor.internal:8085")), "http://factor.internal:8085"},
		{"factor.evaluate", NewFactorEvaluateTool(client.NewFactorClient("http://factor.internal:8085")), "http://factor.internal:8085"},
		{"factor.validate", NewValidateFactorTool(client.NewExpressionClient("http://factor.internal:8086")), "http://factor.internal:8086"},
		{"factor.ic", NewComputeFactorICTool(client.NewFactorClient("http://factor.internal:8085")), "http://factor.internal:8085"},
		{"strategy.list", NewStrategyListTool(client.NewStrategyClient("http://factor.internal:8087")), "http://factor.internal:8087"},
		{"strategy.get", NewStrategyGetTool(client.NewStrategyClient("http://factor.internal:8087")), "http://factor.internal:8087"},
	}
	for _, tc := range cases {
		targets, declared := tools.DeclaredNetworkTargets(tc.tool)
		require.True(t, declared, "%s 必须实现 NetworkDeclarer", tc.name)
		require.Len(t, targets, 1, tc.name)
		assert.Equal(t, tc.want, targets[0].String(), tc.name)
	}
}

// TestToolDeclareNetwork_UnparseableEndpointFailsClosed 钉住「端点解析不出
// 主机」时工具声明为空——不是「不限」。
func TestToolDeclareNetwork_UnparseableEndpointFailsClosed(t *testing.T) {
	tool := NewFactorComputeTool(client.NewFactorClient("factor.internal:8085")) // scheme=opaque, 没有 Host
	targets, declared := tools.DeclaredNetworkTargets(tool)
	assert.True(t, declared)
	assert.Empty(t, targets)

	err := tools.CheckNetworkArgs("factor.compute", targets, declared,
		map[string]interface{}{"url": "http://factor.internal:8085/factors"})
	var denial *tools.NetworkDenial
	require.ErrorAs(t, err, &denial)
	assert.Equal(t, tools.NetworkDenialOutOfScope, denial.Kind)
}
