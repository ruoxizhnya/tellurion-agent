package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai/pipeline"
	"tellurion-agent/pkg/ai/validation"
)

// 冗余维的输入来自本轮已有策略（V2 P1b）—— 这一条走**接口**验：
// 一轮探索跑完后，状态接口返回的 verdict 里冗余维必须是真评估过的。
//
// 为什么不只看循环内部：verdict 是给人看的，它的落点是接口/实验日志。
// 只在包内断言的话，「接线对了但没暴露出去」这类问题照样漏得过去。

// varyingExploreRunner 每次尝试返回同一条收益主线加一点噪声 ——
// 一轮参数探索的真实形态：看着各试各的，其实是同一个风险来源。
type varyingExploreRunner struct{}

func (varyingExploreRunner) Execute(ctx context.Context, _ string, _ pipeline.BacktestRunner) (*pipeline.Result, error) {
	seq := pipeline.ExperimentContextFrom(ctx).Seq
	base := lcgSeries(300, 4242)
	own := lcgSeries(300, int64(101+seq*37))
	returns := make([]float64, len(base))
	for i := range returns {
		returns[i] = 0.95*base[i] + 0.05*own[i]
	}
	return &pipeline.Result{
		ID:             "job",
		Status:         pipeline.StageComplete,
		ExperimentID:   int64(seq + 1),
		BacktestResult: resultFromReturns(returns),
	}, nil
}

func lcgSeries(n int, seed int64) []float64 {
	x := seed
	out := make([]float64, n)
	for i := range out {
		x = (x*1103515245 + 12345) % 2147483648
		out[i] = float64(x)/2147483648.0*0.04 - 0.02
	}
	return out
}

func resultFromReturns(returns []float64) *domain.BacktestResult {
	start := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
	values := make([]domain.PortfolioValue, len(returns)+1)
	eq := 1_000_000.0
	values[0] = domain.PortfolioValue{Date: start, TotalValue: eq}
	for i, r := range returns {
		eq *= 1 + r
		values[i+1] = domain.PortfolioValue{Date: start.AddDate(0, 0, i+1), TotalValue: eq}
	}
	return &domain.BacktestResult{
		SharpeRatio:     1.0,
		TotalReturn:     eq/1_000_000.0 - 1,
		TotalTrades:     1,
		PortfolioValues: values,
		Trades: []domain.Trade{{
			Symbol: "600000.SH", Direction: domain.DirectionLong,
			Quantity: 1000, Price: 50, Timestamp: start,
		}},
	}
}

func TestExploreStatus_RedundancyAssessedWithPriorAttempts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := newExploreRouter(NewExploreHandler(varyingExploreRunner{}, nil))

	runID := startRun(t, r, `{"description":"做一个动量策略","max_tries":4,"seed":11}`)
	st := waitDone(t, r, runID)
	require.Len(t, st.Attempts, 4)

	// 第 1 次：本轮还没有已有策略 —— 如实未评估，不默认通过。
	first := st.Attempts[0].Verdict
	require.NotNil(t, first)
	_, ok := first.Dimensions[validation.DimensionRedundancy]
	assert.False(t, ok, "第 1 次没有已有策略，冗余维不该有概率：%v", first.Dimensions)
	assert.Contains(t, first.Unassessed, validation.DimensionRedundancy)

	// 第 4 次：前 3 次成功尝试就是已有输入，冗余维必须给出真结论。
	last := st.Attempts[3].Verdict
	require.NotNil(t, last)
	_, ok = last.Dimensions[validation.DimensionRedundancy]
	require.True(t, ok, "前 3 次成功尝试应成为冗余维的输入，实际未评估：%v", last.Unassessed)
	assert.NotContains(t, last.Unassessed, validation.DimensionRedundancy)
	require.NotNil(t, last.Redundancy)
	assert.Equal(t, 3, last.Redundancy.Compared, "应跟前 3 次尝试比较")
	assert.GreaterOrEqual(t, last.Redundancy.MaxAbsCorr, validation.HighCorrThreshold,
		"同一主线的尝试应被判高相关")

	// 理由文本必须在这份接口返回里，而不是只在日志里。
	var reason string
	for _, c := range last.Challenges {
		if c.Dimension == validation.DimensionRedundancy {
			reason += c.Message
		}
	}
	assert.Contains(t, reason, "3 条", "冗余维的读数说明应写清比较了几条已有策略")
	assert.True(t, strings.Contains(reason, "本轮第"),
		"质疑里应点名是哪一次尝试：%s", reason)
}
