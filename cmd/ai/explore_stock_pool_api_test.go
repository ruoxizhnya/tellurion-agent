package main

// 探索请求里的显式票池与回测区间：接口层只做两件事 —— 形状校验、往下传。
// 这两项都决定票池口径（区间筛时点成分、显式池绕过别名），错传一次就是
// 一整轮的证据都建立在错误口径上。

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai/pipeline"
)

type requestCtxRunner struct {
	mu        sync.Mutex
	pool      []string
	startDate string
	endDate   string
	calls     int
}

func (r *requestCtxRunner) Execute(ctx context.Context, _ string, _ pipeline.BacktestRunner) (*pipeline.Result, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	r.pool = pipeline.StockPoolFrom(ctx)
	r.startDate, r.endDate = pipeline.DateRangeFrom(ctx)
	return &pipeline.Result{
		ID:             "job",
		Status:         pipeline.StageComplete,
		ExperimentID:   1,
		BacktestResult: &domain.BacktestResult{SharpeRatio: 1, TotalTrades: 1},
	}, nil
}

func TestExploreStart_ExplicitPoolAndRangeReachAttempts(t *testing.T) {
	runner := &requestCtxRunner{}
	h := NewExploreHandler(runner, nil)
	// 2026-10-30..2026-11-13 共 11 个交易日；显式区间会触发按窗口 bar 数
	// 派生 lookback 上界（EXPLORE-LOOKBACK-BAR-BOUND），这里注入替身。
	h.windowBars = &fakeWindowBars{bars: 11}
	r := newExploreRouter(h)

	runID := startRun(t, r, `{"description":"做一个动量策略","max_tries":1,
		"stock_pool":["600519.SH","000001.SZ"],"start_date":"2026-10-30","end_date":"2026-11-13"}`)
	waitDone(t, r, runID)

	runner.mu.Lock()
	defer runner.mu.Unlock()
	require.Equal(t, 1, runner.calls)
	assert.Equal(t, []string{"600519.SH", "000001.SZ"}, runner.pool, "显式票池必须传到每次尝试")
	assert.Equal(t, "2026-10-30", runner.startDate)
	assert.Equal(t, "2026-11-13", runner.endDate)
}

func TestExploreStart_HalfRangeIsRejected(t *testing.T) {
	r := newExploreRouter(NewExploreHandler(&requestCtxRunner{}, nil))

	w := postJSON(r, "/api/explore/runs", `{"description":"动量策略","start_date":"2026-10-30"}`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestExploreStart_BlankPoolEntryIsRejected(t *testing.T) {
	r := newExploreRouter(NewExploreHandler(&requestCtxRunner{}, nil))

	w := postJSON(r, "/api/explore/runs", `{"description":"动量策略","stock_pool":["600519.SH"," "]}`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}
