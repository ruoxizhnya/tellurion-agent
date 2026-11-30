package yaml

// 提交给 core 的 lookback 参数必须与表达式窗口同源。
//
// 已有的 lookback_param_test 只钉住「表达式随参数变」；这里补的是另一半：
// core 在 provenance 校验里要求 strategy_params["lookback"] >= 1，缺省 0 会
// 直接 500。搜索控制器给的参数名是 lookback_days —— 只对齐表达式、不对齐
// lookback，链路照样断在 core 的校验上。

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai/intent"
)

func TestGenerate_LookbackParamFollowsSearchWindow(t *testing.T) {
	i := &intent.Intent{
		StrategyType: intent.StrategyTypeMomentum,
		StrategyName: "momentum",
		Universe:     "csi300",
		Parameters: []intent.Parameter{
			{Name: "lookback_days", Type: "int", Value: 5},
		},
	}

	resolved, err := ResolveExpression(NewGenerator().Generate(i))
	require.NoError(t, err)

	assert.Equal(t, 5, resolved.Params["lookback"], "lookback 必须跟搜索窗口一致")
	assert.Contains(t, resolved.Params["signal_expr"], "5)", "表达式窗口也应当是同一个数")
}

func TestGenerate_DefaultLookbackParamWhenNoWindow(t *testing.T) {
	i := &intent.Intent{StrategyType: intent.StrategyTypeMomentum, StrategyName: "momentum", Universe: "csi300"}

	resolved, err := ResolveExpression(NewGenerator().Generate(i))
	require.NoError(t, err)

	assert.Equal(t, defaultLookback, resolved.Params["lookback"],
		"没给窗口时也必须提交 >=1 的 lookback，否则 core 会 500")
}

func TestGenerate_ExplicitLookbackParamWins(t *testing.T) {
	i := &intent.Intent{
		StrategyType: intent.StrategyTypeMomentum,
		StrategyName: "momentum",
		Universe:     "csi300",
		Parameters: []intent.Parameter{
			{Name: "lookback", Type: "int", Value: 60},
			{Name: "lookback_days", Type: "int", Value: 5},
		},
	}

	resolved, err := ResolveExpression(NewGenerator().Generate(i))
	require.NoError(t, err)
	assert.Equal(t, 60, resolved.Params["lookback"], "显式 lookback 优先于搜索窗口")
}
