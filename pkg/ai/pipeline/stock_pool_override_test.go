package pipeline

// ctx 级覆盖的验收：显式票池与回测区间必须真的传到回测那一步。
//
// 两者都不是展示字段：区间决定时点成分取哪一段，票池决定到底跑哪些票。
// 只把值塞进 ctx、没接到 runBacktest，就等于什么都没做。

import (
	"context"
	"testing"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai"
)

type poolRecordingRunner struct {
	pool      []string
	startDate string
	endDate   string
	calls     int
}

func (r *poolRecordingRunner) RunBacktest(_ context.Context, _ string, pool []string, startDate, endDate string) (*domain.BacktestResult, error) {
	r.calls++
	r.pool, r.startDate, r.endDate = pool, startDate, endDate
	return &domain.BacktestResult{TotalTrades: 3, TotalReturn: 0.05}, nil
}

func (r *poolRecordingRunner) RunBacktestWithParams(
	ctx context.Context, name string, _ map[string]any, pool []string, startDate, endDate string,
) (*domain.BacktestResult, error) {
	return r.RunBacktest(ctx, name, pool, startDate, endDate)
}

func TestExecute_ExplicitStockPoolOverridesUniverse(t *testing.T) {
	p := newTestPipeline(&ai.MockClient{})
	runner := &poolRecordingRunner{}
	pool := []string{"600519.SH", "000001.SZ"}

	_, err := p.Execute(WithStockPool(context.Background(), pool), "动量策略，沪深300", runner)
	require.NoError(t, err)
	require.Equal(t, 1, runner.calls)
	assert.Equal(t, pool, runner.pool, "调用方显式票池必须覆盖 YAML/意图里的 csi300")
}

func TestExecute_DateRangeOverrideReachesBacktest(t *testing.T) {
	p := newTestPipeline(&ai.MockClient{})
	runner := &poolRecordingRunner{}

	_, err := p.Execute(WithDateRange(context.Background(), "2026-10-30", "2026-11-13"), "动量策略", runner)
	require.NoError(t, err)
	require.Equal(t, 1, runner.calls)
	assert.Equal(t, "2026-10-30", runner.startDate)
	assert.Equal(t, "2026-11-13", runner.endDate)
}

func TestExecute_WithoutOverrideKeepsYAMLDefaults(t *testing.T) {
	p := newTestPipeline(&ai.MockClient{})
	runner := &poolRecordingRunner{}

	_, err := p.Execute(context.Background(), "动量策略", runner)
	require.NoError(t, err)
	require.Equal(t, 1, runner.calls)
	assert.Equal(t, "2020-01-01", runner.startDate, "没有覆盖时必须保持 YAML 默认区间")
	assert.Equal(t, "2024-01-01", runner.endDate)
}

func TestStockPoolFrom_EmptyByDefault(t *testing.T) {
	assert.Empty(t, StockPoolFrom(context.Background()))
	start, end := DateRangeFrom(context.Background())
	assert.Empty(t, start)
	assert.Empty(t, end)
}
