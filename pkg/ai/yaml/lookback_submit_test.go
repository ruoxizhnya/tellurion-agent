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

	// 提交的 lookback 是 **evaluator 拿到的 bar 数**，不是公式里的窗口数：
	// 动量模板是 ts_pct_change(close, 5)，要 6 根才有非 NaN 的最后一个点。
	// 两者同为 5 时最后一点恒 NaN、整列信号为空，回测静默 zero_trades。
	assert.Equal(t, 6, resolved.Params["lookback"],
		"lookback 必须够算：ts_pct_change(5) 要 6 根 bar")
	assert.Contains(t, resolved.Params["signal_expr"], "5)", "表达式窗口仍是 5")
}

// 调用方显式给了更大的窗口时不能被「最少 bar 数」压回去：bump 只是下限。
func TestGenerate_ExplicitLookbackNotShrunkByTemplateFloor(t *testing.T) {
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
	assert.Equal(t, 60, resolved.Params["lookback"], "显式更大的 lookback 保持原值")
}

func TestGenerate_DefaultLookbackParamWhenNoWindow(t *testing.T) {
	i := &intent.Intent{StrategyType: intent.StrategyTypeMomentum, StrategyName: "momentum", Universe: "csi300"}

	resolved, err := ResolveExpression(NewGenerator().Generate(i))
	require.NoError(t, err)

	assert.Equal(t, defaultLookback+1, resolved.Params["lookback"],
		"没给窗口时也要提交 >=1 且够算的 lookback（默认动量为 ts_pct_change(20)）")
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
