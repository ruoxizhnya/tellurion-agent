package main

// v2 口径：因果叙述环节也必须留下可判定状态。
//
// 之前 narrator 为 nil 或叙述失败时直接 return —— 观察页与库里都只看到
// 「没有因果维」，与「讲了且没问题」无从区分。这里钉住四个分支：未启用 /
// 失败 / 没有可叙述对象 / 正常完成。

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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
	"tellurion-agent/pkg/aistore"
)

type errNarrator struct{}

func (errNarrator) Narrate(context.Context, validation.CausalRequest) (*validation.CausalTheory, error) {
	return nil, errors.New("AI API returned status 402")
}

type okNarrator struct{}

func (okNarrator) Narrate(context.Context, validation.CausalRequest) (*validation.CausalTheory, error) {
	min := 0.0
	return &validation.CausalTheory{
		Mechanism: "动量延续",
		Predictions: []validation.Prediction{{
			Kind: validation.PredictionTradeCount, Statement: "至少成交 0 笔", Min: &min,
		}},
	}, nil
}

type degradedRecorder struct {
	mu      sync.Mutex
	patches map[int64]map[string]aistore.DegradedStep
}

func (d *degradedRecorder) MergeDegradation(_ context.Context, id int64, patch json.RawMessage) error {
	var p map[string]aistore.DegradedStep
	if err := json.Unmarshal(patch, &p); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.patches == nil {
		d.patches = map[int64]map[string]aistore.DegradedStep{}
	}
	if d.patches[id] == nil {
		d.patches[id] = map[string]aistore.DegradedStep{}
	}
	for k, v := range p {
		d.patches[id][k] = v
	}
	return nil
}

func newCausalTestOut(expID int64) *loop.RunResult {
	return &loop.RunResult{Best: &loop.Attempt{
		Seq:          1,
		ExperimentID: expID,
		Verdict:      &validation.Verdict{Dimensions: map[string]float64{}},
		Result:       &pipeline.Result{},
	}}
}

func TestReviewBestCausally_NarratorMissingIsDisabledNotBlank(t *testing.T) {
	rec := &degradedRecorder{}
	h := NewExploreHandler(nil, nil)
	h.degradations = rec
	out := newCausalTestOut(42)

	h.reviewBestCausally(context.Background(), &exploreRun{}, "run-1", "动量策略", out)

	step, ok := out.Best.Result.Degraded["causal"]
	require.True(t, ok, "没配叙述者也要有状态，不能留空")
	assert.Equal(t, aistore.DegradedDisabled, step.State)
	assert.Contains(t, rec.patches[42]["causal"].Reason, "未配置")
}

func TestReviewBestCausally_NarrationFailureIsFailed(t *testing.T) {
	rec := &degradedRecorder{}
	h := NewExploreHandler(nil, nil)
	h.degradations = rec
	h.narrator = errNarrator{}
	out := newCausalTestOut(7)

	h.reviewBestCausally(context.Background(), &exploreRun{}, "run-1", "动量策略", out)

	step := out.Best.Result.Degraded["causal"]
	assert.Equal(t, aistore.DegradedFailed, step.State)
	assert.Contains(t, step.Reason, "402", "失败原因要可判定")
	assert.Contains(t, rec.patches[7]["causal"].Reason, "402")
}

func TestReviewBestCausally_NoVerdictIsSkipped(t *testing.T) {
	rec := &degradedRecorder{}
	h := NewExploreHandler(nil, nil)
	h.degradations = rec
	h.narrator = okNarrator{}
	out := newCausalTestOut(9)
	out.Best.Verdict = nil

	h.reviewBestCausally(context.Background(), &exploreRun{}, "run-1", "动量策略", out)

	step := out.Best.Result.Degraded["causal"]
	assert.Equal(t, aistore.DegradedSkipped, step.State)
	assert.NotEmpty(t, step.Reason)
	assert.Equal(t, aistore.DegradedSkipped, rec.patches[9]["causal"].State,
		"没有可叙述的对象时库里也要有可判定状态")
}

// 整轮尝试都失败时 out.Best 为 nil —— 因果状态仍必须落库，落在最后一次
// 已落库的尝试上，而不是让 params.degraded 里连 causal 键都不存在。
func TestReviewBestCausally_NoCandidateStillPersists(t *testing.T) {
	rec := &degradedRecorder{}
	h := NewExploreHandler(nil, nil)
	h.degradations = rec
	h.narrator = okNarrator{}
	out := &loop.RunResult{Tries: []loop.Attempt{
		{Seq: 1, ExperimentID: 5, Result: &pipeline.Result{}},
		{Seq: 2, ExperimentID: 6, Result: &pipeline.Result{}},
	}}

	h.reviewBestCausally(context.Background(), &exploreRun{}, "run-1", "动量策略", out)

	require.Nil(t, out.Best)
	for _, attempt := range out.Tries {
		assert.Equal(t, aistore.DegradedSkipped, attempt.Result.Degraded["causal"].State,
			"没有候选时每一行观察数据都要看到状态，不能有 null")
	}
	assert.Equal(t, aistore.DegradedSkipped, rec.patches[5]["causal"].State)
	assert.Equal(t, aistore.DegradedSkipped, rec.patches[6]["causal"].State)
}

// 叙述者未配置 + 没有候选：走 disabled 分支，同样要落到库里的最后一行。
func TestReviewBestCausally_NoCandidateAndNoNarratorIsDisabledOnLastAttempt(t *testing.T) {
	rec := &degradedRecorder{}
	h := NewExploreHandler(nil, nil)
	h.degradations = rec
	out := &loop.RunResult{Tries: []loop.Attempt{
		{Seq: 3, ExperimentID: 12, Result: &pipeline.Result{}},
	}}

	h.reviewBestCausally(context.Background(), &exploreRun{}, "run-1", "动量策略", out)

	assert.Equal(t, aistore.DegradedDisabled, out.Tries[0].Result.Degraded["causal"].State)
	assert.Equal(t, aistore.DegradedDisabled, rec.patches[12]["causal"].State)
}

func TestReviewBestCausally_SuccessIsOK(t *testing.T) {
	rec := &degradedRecorder{}
	h := NewExploreHandler(nil, nil)
	h.degradations = rec
	h.narrator = okNarrator{}
	run := &exploreRun{}
	out := newCausalTestOut(11)

	h.reviewBestCausally(context.Background(), run, "run-1", "动量策略", out)

	assert.Equal(t, aistore.DegradedOK, out.Best.Result.Degraded["causal"].State)
	assert.NotNil(t, out.Best.Verdict.Causal, "成功时必须真的挂上因果维")
}

// 观察页读面：degraded 必须出现在尝试视图里，否则「可见」只存在于库里。
type degradedRunner struct{}

func (degradedRunner) Execute(ctx context.Context, _ string, _ pipeline.BacktestRunner) (*pipeline.Result, error) {
	return &pipeline.Result{
		ID:           "job",
		Status:       pipeline.StageComplete,
		ExperimentID: 99,
		BacktestResult: &domain.BacktestResult{
			SharpeRatio: 1.1, TotalTrades: 5,
		},
	}, nil
}

func TestExploreStatus_AttemptViewCarriesDegraded(t *testing.T) {
	rec := &degradedRecorder{}
	h := NewExploreHandler(degradedRunner{}, nil)
	h.degradations = rec
	r := newExploreRouter(h)

	runID := startRun(t, r, `{"description":"动量策略","max_tries":1}`)
	waitDone(t, r, runID)

	// 因果状态在 run 收尾**之后**才写，与 done 标记有一小段先后，轮询等它。
	require.Eventually(t, func() bool {
		s := getStatus(t, r, runID)
		return len(s.Attempts) == 1 &&
			s.Attempts[0].Degraded["causal"].State == aistore.DegradedDisabled
	}, 2*time.Second, 20*time.Millisecond, "尝试视图里必须能看到因果维的降级状态")
}

func getStatus(t *testing.T, r *gin.Engine, runID string) ExploreStatusResponse {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/explore/runs/"+runID, nil))
	require.Equal(t, http.StatusOK, w.Code)
	var resp ExploreStatusResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	return resp
}
