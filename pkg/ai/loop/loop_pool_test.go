package loop

// 区间 / 票池的注入：handler 在请求里给了它们，控制器就必须把它们带进每次
// 尝试的 ctx。只存在 Config 里、没进 ctx，等于 pipeline 永远看不到。

import (
	"context"
	"testing"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai/pipeline"
)

type rangeCapturingRunner struct {
	pool      []string
	startDate string
	endDate   string
	calls     int
}

func (r *rangeCapturingRunner) Execute(ctx context.Context, _ string, _ pipeline.BacktestRunner) (*pipeline.Result, error) {
	r.calls++
	r.pool = pipeline.StockPoolFrom(ctx)
	r.startDate, r.endDate = pipeline.DateRangeFrom(ctx)
	return &pipeline.Result{
		ID:             "job",
		Status:         pipeline.StageComplete,
		BacktestResult: &domain.BacktestResult{SharpeRatio: 1, TotalTrades: 1},
	}, nil
}

func TestRun_InjectsDateRangeAndStockPool(t *testing.T) {
	runner := &rangeCapturingRunner{}
	ctrl := NewController(runner, &scriptedProposer{}, nil).WithCommittee(approvingCommittee{})

	out, err := ctrl.Run(context.Background(), Config{
		RunID:       "run-1",
		Description: "动量策略",
		MaxTries:    1,
		StartDate:   "2026-10-30",
		EndDate:     "2026-11-13",
		StockPool:   []string{"600519.SH", "000001.SZ"},
	})
	require.NoError(t, err)
	require.Len(t, out.Tries, 1)
	require.Equal(t, 1, runner.calls)

	assert.Equal(t, "2026-10-30", runner.startDate)
	assert.Equal(t, "2026-11-13", runner.endDate)
	assert.Equal(t, []string{"600519.SH", "000001.SZ"}, runner.pool)
}

func TestRun_RejectsHalfDateRange(t *testing.T) {
	ctrl := NewController(&rangeCapturingRunner{}, &scriptedProposer{}, nil).WithCommittee(approvingCommittee{})

	_, err := ctrl.Run(context.Background(), Config{
		Description: "动量策略", MaxTries: 1, StartDate: "2026-10-30",
	})
	require.Error(t, err, "只给一头区间是配置错误，不能自己补一个默认值")
	assert.Contains(t, err.Error(), "start")
}
