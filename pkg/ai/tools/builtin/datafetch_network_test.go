package builtin

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-agent/pkg/ai/tools"
)

// TestDataToolsNetworkDeclaration 钉住生产默认装配下的出网声明：
// data 三工具的声明必须来自构造期 baseURL（不是运行期参数），否则「工具
// 声明了什么」与「它实际连哪里」会各说各话。
func TestDataToolsNetworkDeclaration(t *testing.T) {
	client := NewDataSourceClient("http://data.internal:8081", nil)
	for _, tool := range []tools.Tool{
		NewDataOHLCVTool(client),
		NewDataStocksTool(client),
		NewDataFundamentalsTool(client),
	} {
		targets, declared := tools.DeclaredNetworkTargets(tool)
		require.True(t, declared, "%s 必须实现 NetworkDeclarer", tool.Name())
		require.Len(t, targets, 1, "%s 只应声明 data-service 一个目标", tool.Name())
		assert.Equal(t, "http://data.internal:8081", targets[0].String(), tool.Name())
	}
}

// TestDataSourceClientUnparseableBaseURLDeclaresNothing 钉住 fail-closed：
// baseURL 解析不出主机时，工具「什么都没声明」，运行期一律被拒。
func TestDataSourceClientUnparseableBaseURLDeclaresNothing(t *testing.T) {
	client := NewDataSourceClient("data.internal:8081", nil) // 解析得到 opaque，没有 Host
	tool := NewDataOHLCVTool(client)

	targets, declared := tools.DeclaredNetworkTargets(tool)
	assert.True(t, declared)
	assert.Empty(t, targets, "解析不出主机时不得声明任何目标")

	err := tools.CheckNetworkArgs("data.ohlcv", targets, declared,
		map[string]interface{}{"url": "http://data.internal:8081/ohlcv"})
	var denial *tools.NetworkDenial
	require.ErrorAs(t, err, &denial)
	assert.Equal(t, tools.NetworkDenialOutOfScope, denial.Kind)
}
