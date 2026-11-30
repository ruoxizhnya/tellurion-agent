package pipeline

// v2 口径：降级与未评估必须可见。
//
// 模型 402 时整轮仍要能跑（规则意图 + 表达式策略），但库里必须能查到
// 「这一轮降级了、降在哪、为什么」；代码产物与因果叙述各自也要有状态，
// 留空等于把「没做」伪装成「没问题」。

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai"
	"tellurion-agent/pkg/ai/intent"
	yamlgen "tellurion-agent/pkg/ai/yaml"
	"tellurion-agent/pkg/aistore"
)

// failingLLMParser 构造一个「模型必定 402」的意图解析器。
func failingLLMParser(t *testing.T) *intent.Parser {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusPaymentRequired)
	}))
	t.Cleanup(srv.Close)
	c, err := ai.NewClientWithOptions(
		ai.WithAPIKey("test-key"), ai.WithAPIURL(srv.URL), ai.WithModel("DeepSeek-V4.1-Flash"))
	require.NoError(t, err)
	return intent.NewParserWithClient(c)
}

func newDegradedPipeline(t *testing.T, parser *intent.Parser, client ai.LLMClient, sink ExperimentSink, opts ...PipelineOption) *Pipeline {
	t.Helper()
	opts = append([]PipelineOption{WithExperimentSink(sink)}, opts...)
	return NewPipelineWithDeps(parser, yamlgen.NewGenerator(), client, opts...)
}

func TestExecute_LLMFailureIsRecordedNotSwallowed(t *testing.T) {
	sink := &memSink{}
	p := newDegradedPipeline(t, failingLLMParser(t), &ai.MockClient{}, sink)
	runner := &mockBacktestRunner{result: &domain.BacktestResult{TotalTrades: 3, TotalReturn: 0.1, SharpeRatio: 1.2}}

	result, err := p.Execute(context.Background(), "动量策略", runner)
	require.NoError(t, err, "模型 402 不得让整轮尝试失败")
	require.NotNil(t, result)
	assert.Equal(t, StageComplete, result.Status)

	step, ok := result.Degraded["intent"]
	require.True(t, ok, "降级必须留在结果里（观察页要能看见）")
	assert.Equal(t, aistore.DegradedFailed, step.State)
	assert.Contains(t, step.Reason, "402", "原因要可判定，而不是一句「失败」")

	// 库里那行也要有 —— 只在内存可见等于缺陷没修。
	require.Len(t, sink.inserted, 1)
	merged := sink.merged[sink.inserted[0].ID]
	require.Contains(t, merged, "intent")
	assert.Equal(t, aistore.DegradedFailed, merged["intent"].State)
}

func TestExecute_CodeArtifactDisabledByDefault(t *testing.T) {
	sink := &memSink{}
	// 默认装配（不传 WithCodeArtifact）：即使 AI 已配置，也不生成产物。
	p := newDegradedPipeline(t, intent.NewParserWithClient(nil),
		&ai.MockClient{Configured: true, ChatResponse: "package plugins\n"}, sink)
	runner := &mockBacktestRunner{result: &domain.BacktestResult{TotalTrades: 1, TotalReturn: 0.01, SharpeRatio: 0.5}}

	result, err := p.Execute(context.Background(), "动量策略", runner)
	require.NoError(t, err)

	step, ok := result.Degraded["code_artifact"]
	require.True(t, ok, "通道关闭也要有状态，不能留空")
	assert.Equal(t, aistore.DegradedDisabled, step.State)
	assert.Contains(t, step.Reason, "ADR-024")
	assert.Empty(t, result.GeneratedCode, "默认不调模型生成产物")
	require.Contains(t, sink.merged[sink.inserted[0].ID], "code_artifact")
}

func TestExecute_CodeArtifactStatesAreExplicit(t *testing.T) {
	cases := []struct {
		name   string
		client ai.LLMClient
		state  string
		reason string
	}{
		{"未配置", &ai.MockClient{Configured: false}, aistore.DegradedDisabled, "未配置"},
		// generateStrategyCode 走 Chat 而不是 GenerateStrategyCode，
		// 所以要注 ChatErr 才能命中「生成失败」这条路径。
		{"生成失败", &ai.MockClient{Configured: true, ChatErr: errors.New("boom")}, aistore.DegradedFailed, "boom"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sink := &memSink{}
			p := newDegradedPipeline(t, intent.NewParserWithClient(nil), tc.client, sink, WithCodeArtifact())
			runner := &mockBacktestRunner{result: &domain.BacktestResult{TotalTrades: 1, TotalReturn: 0.01, SharpeRatio: 0.5}}

			result, err := p.Execute(context.Background(), "动量策略", runner)
			require.NoError(t, err)

			step, ok := result.Degraded["code_artifact"]
			require.True(t, ok, "代码产物环节必须有状态，不能留空")
			assert.Equal(t, tc.state, step.State)
			assert.Contains(t, step.Reason, tc.reason)

			require.Contains(t, sink.merged[sink.inserted[0].ID], "code_artifact")
		})
	}
}

func TestExecute_DegradedDoesNotBlockBacktest(t *testing.T) {
	sink := &memSink{}
	p := newDegradedPipeline(t, intent.NewParserWithClient(nil), &ai.MockClient{}, sink)
	runner := &mockBacktestRunner{result: &domain.BacktestResult{TotalTrades: 2, TotalReturn: 0.02, SharpeRatio: 0.8}}

	result, err := p.Execute(context.Background(), "动量策略", runner)
	require.NoError(t, err)
	require.NotNil(t, result.BacktestResult, "降级不阻断回测")
	assert.Equal(t, 2, result.BacktestResult.TotalTrades)
	require.Len(t, sink.completed, 1)
	assert.Empty(t, sink.completed[0].errMsg, "降级不是失败，实验仍应收尾为 completed")
}
