package intent

// v2 口径：模型调用失败不许被静默吞掉。
//
// 真栈上 AI_API_KEY 命中 402 时，规则解析照常产出可执行意图、实验照常
// completed —— 从库里完全看不出「意图不是模型给的」。ParseDetailed 的职责
// 就是把这件事变成可判定的状态：不中断链路，但必须说清楚这一轮降级了。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai"
)

func newParserAgainst(t *testing.T, handler http.HandlerFunc) *Parser {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := ai.NewClientWithOptions(
		ai.WithAPIKey("test-key"),
		ai.WithAPIURL(srv.URL),
		ai.WithModel("DeepSeek-V4.1-Flash"),
	)
	require.NoError(t, err)
	return NewParserWithClient(c)
}

func TestParseDetailed_LLMFailureIsReportedNotSwallowed(t *testing.T) {
	p := newParserAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"error":{"message":"insufficient balance"}}`))
	})

	intent, enhancement, err := p.ParseDetailed(context.Background(), "动量策略")
	require.NoError(t, err, "模型失败不得让整轮解析失败")
	require.NotNil(t, intent, "规则结果仍然可执行")
	assert.Equal(t, "failed", enhancement.State)
	assert.Contains(t, enhancement.Reason, "402", "状态要带可判定原因（HTTP 402）")
}

func TestParseDetailed_DisabledWhenNoClientConfigured(t *testing.T) {
	p := NewParserWithClient(nil)

	intent, enhancement, err := p.ParseDetailed(context.Background(), "动量策略")
	require.NoError(t, err)
	require.NotNil(t, intent)
	assert.Equal(t, "disabled", enhancement.State)
	assert.NotEmpty(t, enhancement.Reason, "未启用也要有原因，不能只留一个状态词")
}

func TestParseDetailed_OKWhenLLMSucceeds(t *testing.T) {
	p := newParserAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"{\"strategy_type\":\"momentum\",\"strategy_name\":\"llm_momentum\"}"}}]}`))
	})

	intent, enhancement, err := p.ParseDetailed(context.Background(), "动量策略")
	require.NoError(t, err)
	require.NotNil(t, intent)
	assert.Equal(t, "ok", enhancement.State)
	assert.Empty(t, enhancement.Reason)
	assert.Equal(t, "llm_momentum", intent.StrategyName, "成功时必须用模型结果覆盖规则结果")
}

func TestParse_StillReturnsIntentOnLLMFailure(t *testing.T) {
	p := newParserAgainst(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusPaymentRequired)
	})

	// 兼容入口：老调用方不关心状态，但不能因为模型挂了就拿不到意图。
	intent, err := p.Parse(context.Background(), "动量策略")
	require.NoError(t, err)
	require.NotNil(t, intent)
	assert.Equal(t, StrategyTypeMomentum, intent.StrategyType)
}
