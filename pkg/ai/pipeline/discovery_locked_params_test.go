package pipeline

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai/agents"
	"tellurion-agent/pkg/ai/client"
	"tellurion-agent/pkg/ai/gene_pool"
)

// V-40.P2 校验腿在 pipeline 的落点：
//  1. run 级声明（DiscoveryConfig.LockedParams）→ L3/L4 真的带锁发请求；
//  2. 没有声明 → 不可校验且**不算通过**，原因点名缺哪些键与去哪儿配；
//  3. 把「不可校验当通过」改回旧行为必须红（见 mutation.log）。

type pipelineExprValidator struct{}

func (pipelineExprValidator) Validate(_ context.Context, expression string) (*client.ExpressionValidation, error) {
	return &client.ExpressionValidation{Valid: true, Inputs: []string{"close"}, AST: expression}, nil
}

type pipelineSampler struct{}

func (pipelineSampler) ComputeFactor(_ context.Context, _ client.ComputeFactorRequest) (map[string][]float64, error) {
	return map[string][]float64{"000001.SZ": {1, 2, 3}}, nil
}

type pipelineBacktestServer struct {
	mu     sync.Mutex
	reqs   []client.BacktestRequest
	status int
	body   string
}

func newPipelineBacktestServer(t *testing.T, status int, body string) (*pipelineBacktestServer, *client.BacktestClient) {
	t.Helper()
	s := &pipelineBacktestServer{status: status, body: body}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		var req client.BacktestRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		s.reqs = append(s.reqs, req)
		s.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		code := s.status
		if code == 0 {
			code = http.StatusOK
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(s.body))
	}))
	t.Cleanup(srv.Close)
	return s, client.NewBacktestClient(srv.URL, client.WithInsecureLoopback())
}

func (s *pipelineBacktestServer) Requests() []client.BacktestRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]client.BacktestRequest(nil), s.reqs...)
}

func runLockedDeclaration() map[string]interface{} {
	return map[string]interface{}{
		"fill_timing":     "next_open",
		"slippage_rate":   0.001,
		"commission_rate": 0.0003,
	}
}

// declaredCapitalCtx 是测试里的**显式**本金声明（AD-3 起 core 必填）：
// 走生产同一条通道（client.WithInitialCapital），用例自己给值。
func declaredCapitalCtx(capital float64) context.Context {
	return client.WithInitialCapital(context.Background(), capital)
}

func newPipelineValidateAgent(bt *client.BacktestClient) *agents.ValidateAgent {
	agent := agents.NewValidateAgentWithBacktest(pipelineExprValidator{}, bt)
	agent.SetFactorSampler(pipelineSampler{})
	return agent
}

func newLockedGenes() []*gene_pool.FactorGene {
	return []*gene_pool.FactorGene{
		{ID: "factor-1", Name: "momentum", Formula: "ts_mean(close, 5)", Status: "pending"},
	}
}

// ---- 判据 ①：run 级声明 → L3/L4 真的带锁发请求 ----

func TestDiscoveryValidateFactors_L3CarriesRunLockedParams(t *testing.T) {
	server, bt := newPipelineBacktestServer(t, 0,
		`{"id":"bt-1","status":"completed","sharpe_ratio":1.2,"total_return":0.1}`)
	p := NewDiscoveryPipeline(nil, newPipelineValidateAgent(bt), nil)
	genes := newLockedGenes()

	validated, rejected, unverifiable, issues := p.validateFactors(
		declaredCapitalCtx(1_000_000), genes, agents.L3StandardBacktest, 0, runLockedDeclaration())

	assert.Equal(t, 1, validated)
	assert.Zero(t, rejected)
	assert.Zero(t, unverifiable)
	assert.Empty(t, issues)
	assert.Equal(t, "validated", genes[0].Status)

	reqs := server.Requests()
	require.Len(t, reqs, 1, "每个策略一次 L3 回测")
	require.NotNil(t, reqs[0].LockedParams, "L3 校验回测请求体必须带 locked_params")
	assert.Equal(t, client.LockedParams{
		FillTiming:     "next_open",
		SlippageRate:   0.001,
		CommissionRate: 0.0003,
	}, *reqs[0].LockedParams, "锁值必须逐项等于 run 级声明")
}

func TestDiscoveryValidateFactors_L4CarriesRunLockedParams(t *testing.T) {
	server, bt := newPipelineBacktestServer(t, 0,
		`{"id":"bt-1","status":"completed","sharpe_ratio":0.8,"total_return":0.1}`)
	p := NewDiscoveryPipeline(nil, newPipelineValidateAgent(bt), nil)
	genes := newLockedGenes()

	validated, rejected, _, issues := p.validateFactors(
		declaredCapitalCtx(1_000_000), genes, agents.L4WalkForward, 0, runLockedDeclaration())

	assert.Equal(t, 1, validated, "带锁且无漂移的 walk-forward 应通过：issues=%v", issues)
	assert.Zero(t, rejected)

	reqs := server.Requests()
	require.NotEmpty(t, reqs, "L4 的每个 walk-forward 窗口都是真实回测")
	for i, req := range reqs {
		require.NotNil(t, req.LockedParams, "第 %d 个窗口必须带锁", i)
		assert.Equal(t, "next_open", req.LockedParams.FillTiming)
		assert.Equal(t, 0.001, req.LockedParams.SlippageRate)
		assert.Equal(t, 0.0003, req.LockedParams.CommissionRate)
	}
}

// ---- 判据 ②：无声明 → 不可校验且不通过，点名缺键与配置位置 ----

func TestDiscoveryValidateFactors_UnverifiableIsNotPassed(t *testing.T) {
	server, bt := newPipelineBacktestServer(t, 0,
		`{"id":"bt-1","status":"completed","sharpe_ratio":1.2,"total_return":0.1}`)
	p := NewDiscoveryPipeline(nil, newPipelineValidateAgent(bt), nil)
	genes := newLockedGenes()

	validated, rejected, unverifiable, issues := p.validateFactors(
		declaredCapitalCtx(1_000_000), genes, agents.L3StandardBacktest, 0, nil)

	assert.Zero(t, validated, "没有锁定口径的策略不许通过校验阶段")
	assert.Equal(t, 1, rejected)
	assert.Equal(t, 1, unverifiable)
	assert.Equal(t, "rejected", genes[0].Status)

	require.Len(t, issues, 1)
	joined := strings.Join(issues, "\n")
	for _, want := range []string{
		"factor-1",
		"fill_timing",
		"slippage_rate",
		"commission_rate",
		"DiscoveryConfig.LockedParams",
	} {
		assert.Contains(t, joined, want, "报告要能看出缺哪个键、去哪儿配")
	}
	assert.Empty(t, server.Requests(), "没有声明就不得发出无锁回测请求")
}

// 没有回测客户端时 L3 会「跳过回测但算通过」—— 那也是验证阶段被关掉。
func TestDiscoveryValidateFactors_NoBacktestLegIsNotPassed(t *testing.T) {
	agent := agents.NewValidateAgent(pipelineExprValidator{})
	agent.SetFactorSampler(pipelineSampler{})
	p := NewDiscoveryPipeline(nil, agent, nil)
	genes := newLockedGenes()

	validated, rejected, unverifiable, issues := p.validateFactors(
		declaredCapitalCtx(1_000_000), genes, agents.L3StandardBacktest, 0, runLockedDeclaration())

	assert.Zero(t, validated, "没有真实执行回测的 L3 不算通过")
	assert.Equal(t, 1, rejected)
	assert.Equal(t, 1, unverifiable)
	assert.Contains(t, strings.Join(issues, "\n"), "没有真实执行带锁回测")
}

func TestDiscoveryValidateFactors_DriftIsNotPassed(t *testing.T) {
	server, bt := newPipelineBacktestServer(t, http.StatusBadRequest,
		`{"error":"locked_params_drift: fill_timing 声明 next_open，实际 same_close","code":"locked_params_drift"}`)
	p := NewDiscoveryPipeline(nil, newPipelineValidateAgent(bt), nil)
	genes := newLockedGenes()

	validated, rejected, unverifiable, issues := p.validateFactors(
		declaredCapitalCtx(1_000_000), genes, agents.L3StandardBacktest, 0, runLockedDeclaration())

	assert.Zero(t, validated, "drift 不许当通过")
	assert.Equal(t, 1, rejected)
	assert.Zero(t, unverifiable, "drift 是口径漂移，不是「没声明」")
	assert.Contains(t, strings.Join(issues, "\n"), "锁定口径漂移（不可重试）")
	assert.Len(t, server.Requests(), 1, "drift 不重试")
}

// ---- 产物账：本次 run 用的口径可追 ----

func TestDiscoveryRun_RecordsLockedParamsInResult(t *testing.T) {
	// 没有 LLM 的 research agent ⇒ 0 条假设，但口径账仍要落在结果里。
	researchAgent := agents.NewResearchAgent()
	validateAgent := agents.NewValidateAgent(pipelineExprValidator{})
	p := NewDiscoveryPipeline(researchAgent, validateAgent, nil)

	declaration := runLockedDeclaration()
	result, err := p.Run(context.Background(), DiscoveryConfig{
		Topics:          []string{"momentum"},
		ValidationLevel: agents.L1Syntax,
		LockedParams:    declaration,
	})
	require.NoError(t, err)
	require.NotNil(t, result)

	require.NotNil(t, result.LockedParams, "产物必须记录本次校验用的口径")
	assert.Equal(t, "next_open", result.LockedParams["fill_timing"])
	assert.Equal(t, 0.001, result.LockedParams["slippage_rate"])
	// 报告与配置不共享底层 map：调用方后续改配置不该改写已交付的产物。
	declaration["fill_timing"] = "same_close"
	assert.Equal(t, "next_open", result.LockedParams["fill_timing"])
}
