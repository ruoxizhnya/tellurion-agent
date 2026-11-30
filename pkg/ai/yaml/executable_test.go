package yaml

// DD-09 ②：custom 的处置必须前置。
//
// 执行面只支持表达式类策略：defaultSignalExpression 对 custom 返回 ok=false，
// 生成的 YAML 没有可执行的 expression 段，一直走到 ResolveExpression 才硬失败。
// 这条用例守的是「在生成 YAML / 开回测之前就判死」的那道闸。

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai/intent"
)

func customIntent(params ...intent.Parameter) *intent.Intent {
	return &intent.Intent{
		RawText:      "根据新闻情绪选股",
		StrategyType: intent.StrategyTypeCustom,
		StrategyName: "custom_strategy",
		Parameters:   params,
		Universe:     "csi300",
		Timeframe:    "1d",
	}
}

func TestCheckExecutable_CustomWithoutExpressionIsRejected(t *testing.T) {
	err := CheckExecutable(customIntent(intent.Parameter{
		Name: "lookback_days", Type: "int", Value: 20,
	}))
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrCustomWithoutExpression)
	assert.Contains(t, err.Error(), "custom 需要 expression",
		"报错必须告诉使用者怎么改，而不是只说「不支持」")
	assert.Contains(t, err.Error(), "expression 类",
		"还要给出另一条可行路径：改用 expression 类意图")
}

func TestCheckExecutable_CustomWithExpressionIsAccepted(t *testing.T) {
	err := CheckExecutable(customIntent(intent.Parameter{
		Name: "signal_expr", Type: "string", Value: "cs_rank(ts_pct_change(close, 20)) > 0.8",
	}))
	assert.NoError(t, err)
}

func TestCheckExecutable_BlankExpressionIsRejected(t *testing.T) {
	err := CheckExecutable(customIntent(intent.Parameter{
		Name: "signal_expr", Type: "string", Value: "   ",
	}))
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrCustomWithoutExpression)
}

func TestCheckExecutable_ExpressionTypesPassWithoutExpression(t *testing.T) {
	for _, typ := range []intent.StrategyType{
		intent.StrategyTypeMomentum,
		intent.StrategyTypeMeanReversion,
		intent.StrategyTypeTrendFollowing,
		intent.StrategyTypeBreakout,
		intent.StrategyTypeMultiFactor,
		intent.StrategyTypeValue,
		intent.StrategyTypeQuality,
	} {
		i := &intent.Intent{StrategyType: typ, RawText: "x"}
		assert.NoError(t, CheckExecutable(i), "expression 类意图不该被这道闸拦住：%s", typ)
	}
}

// TestResolveExpression_CustomWithoutExpressionNamesTheFix 守兜底那一层：
// 即使有人绕过 ChecksExecutable 直接喂 YAML，错误也必须点名 custom 的改法。
func TestResolveExpression_CustomWithoutExpressionNamesTheFix(t *testing.T) {
	yamlStr := `strategy:
  name: custom_strategy
  type: custom
  description: 新闻情绪
  parameters:
    lookback_days: 20

backtest:
  start_date: "2022-01-01"
  end_date: "2024-01-01"
  initial_capital: 1000000

data:
  universe: csi300
  timeframe: 1d
`
	_, err := ResolveExpression(yamlStr)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "custom 需要 expression")
	assert.Contains(t, err.Error(), "expression 类")
}
