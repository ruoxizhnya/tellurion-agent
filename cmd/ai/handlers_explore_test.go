package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai/loop"
	"tellurion-agent/pkg/ai/pipeline"
	"tellurion-agent/pkg/ai/validation"
)

// fakeExploreRunner 顶替真实 pipeline。block 非 nil 时会卡住每次尝试，
// 用来观察「正在跑」这个中间状态，以及叫停到底管不管用。
type fakeExploreRunner struct {
	mu    sync.Mutex
	seqs  []int
	block chan struct{}
	// periods > 0 时返回带净值曲线的回测结果 —— 稳健维要净值曲线，
	// 只给 Sharpe 的话那一维评估不了，证不出验证器真的跑了。
	periods int
}

func (f *fakeExploreRunner) Execute(ctx context.Context, description string, runner pipeline.BacktestRunner) (*pipeline.Result, error) {
	ec := pipeline.ExperimentContextFrom(ctx)
	f.mu.Lock()
	f.seqs = append(f.seqs, ec.Seq)
	f.mu.Unlock()

	if f.block != nil {
		<-f.block
	}
	br := &domain.BacktestResult{
		SharpeRatio: float64(ec.Seq) * 0.5,
		TotalTrades: 1,
	}
	if f.periods > 0 {
		start := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
		eq := 1_000_000.0
		br.PortfolioValues = make([]domain.PortfolioValue, f.periods)
		for i := range br.PortfolioValues {
			eq *= 1.0002
			br.PortfolioValues[i] = domain.PortfolioValue{
				Date: start.AddDate(0, 0, i), TotalValue: eq,
			}
		}
		br.Trades = []domain.Trade{{
			Symbol: "600000.SH", Direction: domain.DirectionLong,
			Quantity: 1000, Price: 50, Timestamp: start,
		}}
	}
	return &pipeline.Result{
		ID:             "job",
		Status:         pipeline.StageComplete,
		ExperimentID:   int64(ec.Seq + 1),
		BacktestResult: br,
	}, nil
}

func (f *fakeExploreRunner) seen() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]int, len(f.seqs))
	copy(out, f.seqs)
	return out
}

func newExploreRouter(h *ExploreHandler) *gin.Engine {
	r := gin.New()
	h.RegisterExploreRoutes(r.Group("/api"))
	return r
}

func postJSON(r *gin.Engine, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

func startRun(t *testing.T, r *gin.Engine, body string) string {
	t.Helper()
	w := postJSON(r, "/api/explore/runs", body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	runID, _ := resp["run_id"].(string)
	require.NotEmpty(t, runID)
	return runID
}

// waitDone 轮询直到这一轮跑完（或超时）。异步接口只能这么测。
func waitDone(t *testing.T, r *gin.Engine, runID string) ExploreStatusResponse {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var st ExploreStatusResponse
	for time.Now().Before(deadline) {
		w := httptest.NewRecorder()
		req, _ := http.NewRequest(http.MethodGet, "/api/explore/runs/"+runID, nil)
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &st))
		if !st.Running {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("一轮探索在 5 秒内没跑完，最后状态: %+v", st)
	return st
}

// TestExploreHandler_StartRunsToCompletion：启动 → 轮询 → 拿完整结果。
func TestExploreHandler_StartRunsToCompletion(t *testing.T) {
	tr := &fakeExploreRunner{}
	r := newExploreRouter(NewExploreHandler(tr, nil))

	runID := startRun(t, r, `{"description":"做一个动量策略","max_tries":3}`)
	st := waitDone(t, r, runID)

	assert.Equal(t, runID, st.RunID)
	assert.Equal(t, string(loop.StopExhausted), st.Stopped)
	require.Len(t, st.Attempts, 3)
	for i, a := range st.Attempts {
		assert.Equal(t, i, a.Seq)
		assert.True(t, a.OK)
		assert.NotZero(t, a.ExperimentID, "每次尝试都要落到实验日志里")
	}
	require.NotNil(t, st.BestSeq)
	assert.Equal(t, 2, *st.BestSeq, "Sharpe 递增，最优应是最后一次")
	assert.Equal(t, []int{0, 1, 2}, tr.seen())

	// V-41 P3 生产接线：生产路径必须带委员会结论，且「跳过」不得出现在这里。
	require.NotNil(t, st.Admission, "生产路径必须带委员会结论")
	assert.Equal(t, loop.AdmissionPassed, st.Admission.State)
	assert.False(t, st.Admission.Skipped(), "生产路径上「跳过」必须为 false")
	assert.NotEmpty(t, st.Admission.Evidence, "准入结果要能追到结论引用的证据")
}

// TestExploreHandler_CommitteeNotWired：没有委员会就明确报「未装配」，
// 不是静默开跑 —— 「没有委员会」不等于「没有意见」。
func TestExploreHandler_CommitteeNotWired(t *testing.T) {
	h := NewExploreHandler(&fakeExploreRunner{}, nil).WithCommittee(nil)
	r := newExploreRouter(h)

	w := postJSON(r, "/api/explore/runs", `{"description":"做一个动量策略","max_tries":1}`)
	require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "未装配")

	h.mu.Lock()
	n := len(h.runs)
	h.mu.Unlock()
	assert.Zero(t, n, "未装配时不该注册任何 run")
}

// TestExploreHandler_StopMidway：叫停要真的停 —— 这是观察页那个按钮的意义。
func TestExploreHandler_StopMidway(t *testing.T) {
	tr := &fakeExploreRunner{block: make(chan struct{})}
	r := newExploreRouter(NewExploreHandler(tr, nil))

	runID := startRun(t, r, `{"description":"做一个动量策略","max_tries":50}`)

	// 等第一次尝试真的卡进去，再叫停。
	require.Eventually(t, func() bool { return len(tr.seen()) == 1 }, 2*time.Second, 10*time.Millisecond)

	w := postJSON(r, "/api/explore/runs/"+runID+"/stop", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	close(tr.block) // 放开当前这次，让循环走到下一步的检查点
	st := waitDone(t, r, runID)

	assert.Equal(t, string(loop.StopCancelled), st.Stopped)
	assert.Len(t, st.Attempts, 1, "叫停后不该再开新的尝试")
	assert.Len(t, tr.seen(), 1, "底层也只该被调用一次")
}

// TestExploreHandler_UnknownRunID：查一个不存在的 run 要 404，不是空结果 ——
// 「没这个 run」和「这个 run 一次都没跑」是两回事。
func TestExploreHandler_UnknownRunID(t *testing.T) {
	r := newExploreRouter(NewExploreHandler(&fakeExploreRunner{}, nil))

	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodGet, "/api/explore/runs/nope", nil)
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusNotFound, w.Code)
}

// fakeVerdictSink 顶替 *storage.PostgresStore，记录写进来的裁决。
type fakeVerdictSink struct {
	mu    sync.Mutex
	calls map[int64]json.RawMessage
}

func (f *fakeVerdictSink) RecordVerdict(ctx context.Context, id int64, v json.RawMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[int64]json.RawMessage{}
	}
	f.calls[id] = v
	return nil
}

// TestExploreHandler_VerdictSurfacedAndPersisted：P2-9 接线的端到端取证。
//
// 前五片校验器写完之后全仓零调用 —— 这个测试守的是「裁决真的到了前端、
// 也真的进了实验日志」，少任何一截都算没接上。
func TestExploreHandler_VerdictSurfacedAndPersisted(t *testing.T) {
	tr := &fakeExploreRunner{periods: 300}
	h := NewExploreHandler(tr, nil)
	sink := &fakeVerdictSink{}
	h.verdicts = sink
	r := newExploreRouter(h)

	runID := startRun(t, r, `{"description":"做一个动量策略","max_tries":3}`)
	st := waitDone(t, r, runID)

	require.Len(t, st.Attempts, 3)
	for i, a := range st.Attempts {
		require.NotNil(t, a.Verdict, "第 %d 次尝试没有裁决 —— 验证器没接上", i)
		assert.NotEmpty(t, a.Verdict.Challenges, "第 %d 次的质疑清单是空的", i)
	}

	// exploreBias 必须真的传下去：池子按当前上市名单取 = 幸存者偏差，
	// 偏差维要被评估，而且要给出 blocking 质疑。
	_, ok := st.Attempts[0].Verdict.Dimensions[validation.DimensionBias]
	require.True(t, ok, "偏差维未评估：dimensions=%v", st.Attempts[0].Verdict.Dimensions)
	require.NotNil(t, st.Attempts[0].Verdict.BiasResult)
	// 幸存者子维度按地板值走；整个偏差维是已评估子维度的几何平均
	//（幸存者 0.02 × 复权 0.85），所以看子维度而不是综合值。
	assert.Less(t, st.Attempts[0].Verdict.BiasResult.Survivorship, 0.05)
	assert.Positive(t, st.Attempts[0].Verdict.Blocking, "幸存者偏差应是 blocking 级质疑")

	// 落库：每次尝试一行，且内容是能读的 JSON。
	sink.mu.Lock()
	defer sink.mu.Unlock()
	require.Len(t, sink.calls, 3)
	for id, raw := range sink.calls {
		var v validation.Verdict
		require.NoErrorf(t, json.Unmarshal(raw, &v), "实验 %d 的裁决不是合法 JSON", id)
		assert.NotEmpty(t, v.Challenges)
		assert.NotEmpty(t, v.Weakest, "应该指出最弱的那一维")
	}
}

func floatPtr(v float64) *float64 { return &v }

// fakeNarrator 顶替真 LLM（P2-9f）。它顺便记录自己**看到了什么** ——
// 因果维的立身之本是「预测在看到结果之前做出」，所以叙述者拿到回测结果
// 这件事本身就是 bug。
type fakeNarrator struct {
	theory    *validation.CausalTheory
	err       error
	calls     int
	sawResult bool
}

func (f *fakeNarrator) Narrate(ctx context.Context, req validation.CausalRequest) (*validation.CausalTheory, error) {
	f.calls++
	if req.Result != nil {
		f.sawResult = true
	}
	if f.err != nil {
		return nil, f.err
	}
	return f.theory, nil
}

// TestExploreHandler_CausalAttachedToBestOnly：因果维（P2-9f）的接线取证。
//
// 它是六维里唯一要花一次模型调用的一维，所以节奏是「一轮只给最终候选做
// 一次」。这个测试守三件事：真的跑了、只跑了一次、只挂在最优那一次上。
func TestExploreHandler_CausalAttachedToBestOnly(t *testing.T) {
	tr := &fakeExploreRunner{periods: 300}
	h := NewExploreHandler(tr, nil)
	sink := &fakeVerdictSink{}
	h.verdicts = sink
	n := &fakeNarrator{theory: &validation.CausalTheory{
		Mechanism: "动量：涨得好的票短期继续涨",
		Predictions: []validation.Prediction{
			{Kind: validation.PredictionTradeCount, Statement: "该有几十笔成交",
				Min: floatPtr(10), Max: floatPtr(200)},
		},
	}}
	h.narrator = n
	r := newExploreRouter(h)

	runID := startRun(t, r, `{"description":"做一个动量策略","max_tries":3}`)
	st := waitDone(t, r, runID)

	require.Equal(t, 1, n.calls, "一轮探索只该做一次因果审查")
	assert.False(t, n.sawResult, "回测结果被递给了叙述者 —— 那样它只会照着结果编故事")

	require.NotNil(t, st.BestSeq)
	var best *AttemptView
	for i := range st.Attempts {
		if st.Attempts[i].Seq == *st.BestSeq {
			best = &st.Attempts[i]
		}
	}
	require.NotNil(t, best)
	require.NotNil(t, best.Verdict)
	require.NotNil(t, best.Verdict.Causal, "最优候选应补上因果维")
	assert.Positive(t, best.Verdict.Causal.Testable, "预测应当是可验证的")

	// 落库那份也要跟着更新 —— 日志里的裁决不该永远缺一维。
	sink.mu.Lock()
	raw, ok := sink.calls[best.ExperimentID]
	sink.mu.Unlock()
	require.True(t, ok)
	var v validation.Verdict
	require.NoError(t, json.Unmarshal(raw, &v))
	require.NotNil(t, v.Causal, "写进日志的裁决缺因果维")
}

// TestExploreHandler_CausalFailureLeavesUnassessed：模型调不通时因果维是
// **未评估**，不是通过。审查是附加价值，它也不该有能力把探索搞挂。
func TestExploreHandler_CausalFailureLeavesUnassessed(t *testing.T) {
	tr := &fakeExploreRunner{periods: 300}
	h := NewExploreHandler(tr, nil)
	h.narrator = &fakeNarrator{err: context.DeadlineExceeded}
	r := newExploreRouter(h)

	runID := startRun(t, r, `{"description":"做一个动量策略","max_tries":2}`)
	st := waitDone(t, r, runID)

	require.Len(t, st.Attempts, 2, "因果审查失败不该影响探索本身")
	for i, a := range st.Attempts {
		require.NotNil(t, a.Verdict, "第 %d 次没有裁决", i)
		assert.Nil(t, a.Verdict.Causal, "第 %d 次的因果维应是未评估，不是通过", i)
	}
}

// TestExploreHandler_RejectsMissingDescription：缺描述要 400 ——
// 没有方向就没法探索，默默用默认值跑是在浪费一整轮。
func TestExploreHandler_RejectsMissingDescription(t *testing.T) {
	r := newExploreRouter(NewExploreHandler(&fakeExploreRunner{}, nil))

	w := postJSON(r, "/api/explore/runs", `{"max_tries":3}`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

// P2-4：上市窗口今天没有任何服务提供（core QT-67 已随 SVC-CORE-DATA-RETIRE
// 退役，data 也还没有 point-in-time 端点），所以池子来源只能照实报 current。
// 重开条件见 tellurion-data 仓 TASKS.md 的 ⏸ 条目 —— 届时再加 point_in_time 腿。
func TestExploreBias_KeepsCurrentPoolWithoutListingSource(t *testing.T) {
	h := &ExploreHandler{}
	if got := h.biasInput().PoolSource; got != validation.PoolSourceCurrent {
		t.Fatalf("没有上市窗口服务时必须报 PoolSourceCurrent，got %q", got)
	}
}

func TestBearerTokenFromHeader(t *testing.T) {
	for _, tc := range []struct {
		header string
		want   string
	}{
		{"Bearer abc.def", "abc.def"},
		{"bearer abc.def", "abc.def"},
		{"Bearer   abc.def  ", "abc.def"},
		{"", ""},
		{"Bearer ", ""},
		{"abc.def", ""},
	} {
		if got := bearerTokenFromHeader(tc.header); got != tc.want {
			t.Errorf("bearerTokenFromHeader(%q) = %q, want %q", tc.header, got, tc.want)
		}
	}
}

// TestExploreHandler_SeedReplaysMCTSSequence 是 DBT-18 的端点级复现腿：
// 同一个显式 seed + 同一个提议器，两次跑出的参数与假设序列必须逐字段一致。
func TestExploreHandler_SeedReplaysMCTSSequence(t *testing.T) {
	const body = `{"description":"做一个动量策略","max_tries":4,"seed":123456789,"proposer":"mcts"}`
	r := newExploreRouter(NewExploreHandler(&fakeExploreRunner{}, nil))

	run1 := startRun(t, r, body)
	st1 := waitDone(t, r, run1)
	run2 := startRun(t, r, body)
	st2 := waitDone(t, r, run2)

	assert.Equal(t, int64(123456789), st1.Seed)
	assert.Equal(t, "mcts", st1.Proposer)
	require.Equal(t, len(st1.Attempts), len(st2.Attempts))
	require.NotEmpty(t, st1.Attempts)
	for i := range st1.Attempts {
		assert.Equalf(t, st1.Attempts[i].Params, st2.Attempts[i].Params,
			"第 %d 次参数不可复现", i)
		assert.Equalf(t, st1.Attempts[i].Hypothesis, st2.Attempts[i].Hypothesis,
			"第 %d 次假设不可复现（seed 必须进 hypothesis）", i)
	}
}

// TestExploreHandler_DefaultSeedIsTraced：不传 seed 时退回墙上时钟，
// 但实际值必须出现在启动响应 / 状态响应里，不能静默。
func TestExploreHandler_DefaultSeedIsTraced(t *testing.T) {
	r := newExploreRouter(NewExploreHandler(&fakeExploreRunner{}, nil))

	w := postJSON(r, "/api/explore/runs", `{"description":"做一个动量策略","max_tries":1}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	seed, ok := resp["seed"].(float64)
	require.True(t, ok, "启动响应必须带实际使用的 seed")
	assert.NotZero(t, seed)
	assert.Equal(t, "tpe", resp["proposer"], "不指定时保持既有 TPE 行为")

	runID, _ := resp["run_id"].(string)
	st := waitDone(t, r, runID)
	assert.NotZero(t, st.Seed, "状态响应同样要能查到 seed")
	assert.Equal(t, "tpe", st.Proposer)
}

// TestExploreHandler_UnknownProposer：拼错的提议器要 400，不是静默退回 TPE。
func TestExploreHandler_UnknownProposer(t *testing.T) {
	r := newExploreRouter(NewExploreHandler(&fakeExploreRunner{}, nil))
	w := postJSON(r, "/api/explore/runs", `{"description":"做一个动量策略","proposer":"bogus"}`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}
