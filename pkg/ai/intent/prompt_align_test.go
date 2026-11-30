package intent

// DD-09 ③：提示词与执行面能力对齐。
//
// 提示词此前把 custom 列为合法取值却从不要求表达式，模型于是可以合法地
// 产出一个「执行不了」的意图。这里守的是：custom 在契约层就与 expression
// 绑定 —— 要么带上 signal_expr，要么别选 custom。

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func llmContentServer(t *testing.T, content string) *Parser {
	t.Helper()
	return newParserAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{
			"choices": []any{map[string]any{
				"message": map[string]any{"role": "assistant", "content": content},
			}},
		}
		_ = json.NewEncoder(w).Encode(resp)
	})
}

func findParameter(i *Intent, name string) (Parameter, bool) {
	for _, p := range i.Parameters {
		if p.Name == name {
			return p, true
		}
	}
	return Parameter{}, false
}

func TestLLMPrompt_BindsCustomToExpression(t *testing.T) {
	var body string
	p := newParserAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"{\"strategy_type\":\"momentum\"}"}}]}`))
	})

	_, _, err := p.ParseDetailed(context.Background(), "动量策略")
	require.NoError(t, err)

	assert.Contains(t, body, "signal_expr", "提示词必须给出承载表达式的字段")
	assert.Contains(t, body, "when you choose custom you MUST also return a non-empty signal_expr",
		"选 custom 时必须同时产出表达式，而不是「可选」")
	assert.Contains(t, body, "one of: momentum, mean_reversion, trend_following, breakout, multi_factor, value, quality, custom",
		"custom 仍可被选中，但要看得到它的前提")
}

func TestLLMEnhance_CustomWithExpressionCarriesSignalExpr(t *testing.T) {
	p := llmContentServer(t, `{"strategy_type":"custom","strategy_name":"news_sentiment",`+
		`"signal_expr":"cs_rank(ts_mean(close, 5)) > 0.8"}`)

	it, enhancement, err := p.ParseDetailed(context.Background(), "根据新闻情绪选股")
	require.NoError(t, err)
	require.Equal(t, "ok", enhancement.State)
	require.Equal(t, StrategyTypeCustom, it.StrategyType)

	pv, ok := findParameter(it, "signal_expr")
	require.True(t, ok, "custom 带 expression 时必须把表达式交给执行面")
	assert.Equal(t, "cs_rank(ts_mean(close, 5)) > 0.8", pv.Value)
}

func TestLLMEnhance_CustomWithoutExpressionCarriesNothing(t *testing.T) {
	// 模型违约（选 custom 却没给表达式）时不得伪造一个：让 yaml.CheckExecutable
	// 在前置闸上如实拒绝，而不是拿默认值糊过去。
	p := llmContentServer(t, `{"strategy_type":"custom","strategy_name":"news_sentiment"}`)

	it, _, err := p.ParseDetailed(context.Background(), "根据新闻情绪选股")
	require.NoError(t, err)
	_, ok := findParameter(it, "signal_expr")
	assert.False(t, ok, "没有表达式就是没有，不能凭空造一个")
}

func TestLLMEnhance_IgnoresSignalExprForTypedStrategies(t *testing.T) {
	// 有确定性默认表达式的类型不接受模型现编的表达式：那会让同一句话术
	// 得到不可复现的起点（ADR-023：AI 调旋钮，不重造策略）。
	p := llmContentServer(t, `{"strategy_type":"momentum","strategy_name":"llm_momentum",`+
		`"signal_expr":"cs_rank(close) > 0.9"}`)

	it, _, err := p.ParseDetailed(context.Background(), "动量策略")
	require.NoError(t, err)
	_, ok := findParameter(it, "signal_expr")
	assert.False(t, ok, "表达式类意图使用确定性模板，不被模型覆写")
}
