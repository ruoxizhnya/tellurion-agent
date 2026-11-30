package yaml

// EXPLORE-LOOKBACK-BAR-BOUND：探索的 lookback 搜索上界要按窗口可用 bar 数派生，
// 派生公式里的「默认模板最小 bar 余量」必须与模板自己的算术需求同源。
//
// 这一组测试钉的是同源关系：余量常量一旦与 defaultSignalExpression 的
// RequiredBars 漂移，探索就会重新采到「表达式永远算不出非 NaN 值」的窗口，
// 表现回退成必然 zero_trades —— 而那不会报错。

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai/intent"
)

// TestLookbackBarMargin_FollowsDefaultTemplate：余量 = 默认模板 RequiredBars 在
// lookback 之外的额外需求。动量模板是 ts_pct_change(close, N)，要 N+1 根，
// 所以余量必须是 1；模板改了这条就会红。
func TestLookbackBarMargin_FollowsDefaultTemplate(t *testing.T) {
	const lb = 5
	tpl, ok := defaultSignalExpression(&intent.Intent{
		StrategyType: intent.StrategyTypeMomentum,
		Parameters:   []intent.Parameter{{Name: "lookback_days", Value: lb}},
	})
	require.True(t, ok)
	assert.Equal(t, tpl.RequiredBars-lb, LookbackBarMargin,
		"余量必须等于默认模板在 lookback 之外的额外 bar 需求（表达式：%s）", tpl.Expr)
	assert.Positive(t, LookbackBarMargin, "余量为零等于没给模板留算术空间")
}

// TestLookbackBarMargin_CoversRuleParserTemplates：规则解析器产出的所有
// 使用回看窗口的策略类型，其额外 bar 需求都不得超过这个最小余量。
//
// trend_following 不在列表里：它没有出现在规则解析的类型词表（parser.go 的
// ruleBasedExtract）与默认参数表里，只有 LLM 增强才可能产出；本余量按
// 任务要求的「最小 bar 余量」口径取值，不替 3 倍长窗口预留。
func TestLookbackBarMargin_CoversRuleParserTemplates(t *testing.T) {
	const lb = 5
	for _, typ := range []intent.StrategyType{
		intent.StrategyTypeMomentum,
		intent.StrategyTypeMeanReversion,
		intent.StrategyTypeBreakout,
		intent.StrategyTypeMultiFactor,
		intent.StrategyTypeValue,
		intent.StrategyTypeQuality,
	} {
		t.Run(string(typ), func(t *testing.T) {
			tpl, ok := defaultSignalExpression(&intent.Intent{
				StrategyType: typ,
				Parameters:   []intent.Parameter{{Name: "lookback_days", Value: lb}},
			})
			require.True(t, ok)
			extra := tpl.RequiredBars - lb
			if extra < 0 {
				extra = 0
			}
			assert.LessOrEqual(t, extra, LookbackBarMargin,
				"模板额外需要 %d 根 bar，超过余量 %d（表达式：%s）", extra, LookbackBarMargin, tpl.Expr)
		})
	}
}
