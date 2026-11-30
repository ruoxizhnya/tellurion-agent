package pipeline

// DD-09 ②/①：缺口必须死在「生成 YAML / 开回测」之前，而且要在
// params.degraded 里留下可判定状态 —— 否则使用者拿到的是一轮
// 「completed 但什么都没跑」的假成功。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai"
	"tellurion-agent/pkg/ai/intent"
	yamlgen "tellurion-agent/pkg/ai/yaml"
	"tellurion-agent/pkg/aistore"
)

// guardProbeRunner 记录回测被调用了几次 —— 「前置拒绝」的判据是它一次
// 都不能被调用，而不只是返回值是个错误。
type guardProbeRunner struct{ calls int }

func (g *guardProbeRunner) RunBacktest(context.Context, string, []string, string, string) (*domain.BacktestResult, error) {
	g.calls++
	return &domain.BacktestResult{TotalTrades: 1, TotalReturn: 0.01, SharpeRatio: 0.5}, nil
}

// customDescription 不命中任何规则关键词，规则解析必然落到 custom。
const customDescription = "根据新闻情绪选股"

func newRuleOnlyPipeline(t *testing.T, sink ExperimentSink) *Pipeline {
	t.Helper()
	return NewPipelineWithDeps(intent.NewParserWithClient(nil), yamlgen.NewGenerator(), &ai.MockClient{}, WithExperimentSink(sink))
}

func TestExecute_CustomWithoutExpressionFailsBeforeYAML(t *testing.T) {
	sink := &memSink{}
	runner := &guardProbeRunner{}
	p := newRuleOnlyPipeline(t, sink)

	result, err := p.Execute(context.Background(), customDescription, runner)
	require.Error(t, err, "custom 无 expression 不得一路走到 Stage 3 才失败")
	assert.Nil(t, result.BacktestResult)
	assert.Equal(t, StageFailed, result.Status)
	assert.Contains(t, strings.Join(result.Logs, "\n"), "FAILED at stage generate",
		"判定必须在 generate 阶段之前完成，不能落到 backtest")
	assert.Empty(t, result.YAMLConfig, "判定必须在生成 YAML 之前")
	assert.Zero(t, runner.calls, "判定必须在开回测之前：回测一次都不能被调用")

	step, ok := result.Degraded["expression"]
	require.True(t, ok, "拒绝原因要进 params.degraded，而不是只躺在日志里")
	assert.Equal(t, aistore.DegradedFailed, step.State)
	assert.Contains(t, step.Reason, "custom 需要 expression")

	require.Len(t, sink.inserted, 1)
	merged := sink.merged[sink.inserted[0].ID]
	require.Contains(t, merged, "expression", "库里那行也要能查到")
	assert.Equal(t, aistore.DegradedFailed, merged["expression"].State)
}

func TestExecute_CustomWithExpressionParameterRuns(t *testing.T) {
	sink := &memSink{}
	runner := &guardProbeRunner{}
	p := newRuleOnlyPipeline(t, sink)

	ctx := WithParameterOverrides(context.Background(), map[string]any{
		"signal_expr": "cs_rank(close) > 0.8",
	})
	result, err := p.Execute(ctx, customDescription, runner)
	require.NoError(t, err, "custom 带 expression 时必须可执行，不能一刀切拒绝")
	assert.Equal(t, StageComplete, result.Status)
	assert.Equal(t, 1, runner.calls)
	assert.Contains(t, result.YAMLConfig, "expression:")
	_, rejected := result.Degraded["expression"]
	assert.False(t, rejected, "可执行时不该记一条「expression failed」")
}

func TestExecute_MisdecodedDescriptionIsRejectedAndRecorded(t *testing.T) {
	sink := &memSink{}
	runner := &guardProbeRunner{}
	p := newRuleOnlyPipeline(t, sink)

	// 「动量策略」的 UTF-8 字节被按 GBK 解码后的形态（与 S1 现场同源）。
	result, err := p.Execute(context.Background(), "鍔ㄩ噺绛栫暐", runner)
	require.Error(t, err)
	assert.Zero(t, runner.calls)

	step, ok := result.Degraded["intent"]
	require.True(t, ok, "编码拒绝也要有可判定状态")
	assert.Equal(t, aistore.DegradedFailed, step.State)
	assert.Contains(t, step.Reason, "疑似非 UTF-8 编码或已被错误转码")

	require.Len(t, sink.inserted, 1)
	assert.Contains(t, sink.merged[sink.inserted[0].ID], "intent")
}

// TestExecute_MalformedLLMJSONDegradesWithTrace 守第三类缺口在 pipeline
// 层的留痕：模型回包坏掉时整轮照跑，但「意图不是模型给的」必须可查。
func TestExecute_MalformedLLMJSONDegradesWithTrace(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"{\"strategy_type\":\"momentum\" 2}"}}]}`))
	}))
	t.Cleanup(srv.Close)
	client, err := ai.NewClientWithOptions(
		ai.WithAPIKey("test-key"), ai.WithAPIURL(srv.URL), ai.WithModel("DeepSeek-V4.1-Flash"))
	require.NoError(t, err)

	sink := &memSink{}
	runner := &mockBacktestRunner{result: &domain.BacktestResult{TotalTrades: 2, TotalReturn: 0.02, SharpeRatio: 0.8}}
	p := NewPipelineWithDeps(intent.NewParserWithClient(client), yamlgen.NewGenerator(), &ai.MockClient{}, WithExperimentSink(sink))

	result, err := p.Execute(context.Background(), "动量策略", runner)
	require.NoError(t, err, "坏回包只降级，不阻断")
	require.Equal(t, StageComplete, result.Status)

	step, ok := result.Degraded["intent"]
	require.True(t, ok)
	assert.Equal(t, aistore.DegradedFailed, step.State)
	assert.Contains(t, step.Reason, "failed to parse LLM response")

	merged := sink.merged[sink.inserted[0].ID]
	require.Contains(t, merged, "intent")
	assert.Equal(t, aistore.DegradedFailed, merged["intent"].State)
}
