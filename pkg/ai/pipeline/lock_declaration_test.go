package pipeline

// 锁定口径的创建期闸门（V-40 · 候选 A）判据：
//
//  1. 出网请求里的 locked_params 逐项等于**策略 YAML 里写的那份**；
//  2. YAML 没写 fill_timing ⇒ 一个请求都不发，错误点名 backtest.fill_timing；
//  3. 同一策略版本（策略内容不变）被声明了第二份锁 ⇒ 按 locked_params_drift
//     在创建期拒绝，且第二个请求同样不发；
//  4. 结果里记录的是这次真正下发的那份锁（含策略版本与指纹）。

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-agent/pkg/ai/client"
	yamlgen "tellurion-agent/pkg/ai/yaml"
)

// lockRecordingRunner 记录每次回测从 ctx 里读到的锁声明。
type lockRecordingRunner struct {
	mu   sync.Mutex
	seen []client.LockedParams
}

func (r *lockRecordingRunner) RunBacktest(
	ctx context.Context, _ string, _ []string, _, _ string,
) (*domain.BacktestResult, error) {
	return r.RunBacktestWithParams(ctx, "", nil, nil, "", "")
}

func (r *lockRecordingRunner) RunBacktestWithParams(
	ctx context.Context, _ string, _ map[string]any, _ []string, _, _ string,
) (*domain.BacktestResult, error) {
	locked, _ := client.LockedParamsFromContext(ctx)
	r.mu.Lock()
	r.seen = append(r.seen, locked)
	r.mu.Unlock()
	return &domain.BacktestResult{TotalTrades: 3, SharpeRatio: 1.0}, nil
}

func (r *lockRecordingRunner) requests() []client.LockedParams {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]client.LockedParams(nil), r.seen...)
}

// lockYAMLForPipeline 构造表达式策略 YAML；lockBlock 直接拼进 backtest 段。
func lockYAMLForPipeline(name, lockBlock string) string {
	return "strategy:\n  name: " + name + "\n  type: expression\n" +
		"backtest:\n  start_date: \"2024-01-01\"\n  end_date: \"2024-06-01\"\n" +
		lockBlock +
		"expression:\n  signal:\n    expression: \"cs_rank(close) > 0.8\"\n" +
		"    action: buy\n    direction: long\n    lookback: 20\n"
}

const pipelineFullLockBlock = "  fill_timing: next_open\n  slippage_rate: 0.001\n  commission_rate: 0.0003\n"

func TestPipeline_BacktestCarriesYAMLLock(t *testing.T) {
	p := NewPipeline()
	runner := &lockRecordingRunner{}
	yamlStr := lockYAMLForPipeline("lock_carried",
		"  fill_timing: same_close\n  slippage_rate: 0.0005\n  commission_rate: 0.0002\n")

	result, err := p.ExecuteFromYAML(context.Background(), yamlStr, runner)
	require.NoError(t, err)
	require.Equal(t, StageComplete, result.Status)

	seen := runner.requests()
	require.Len(t, seen, 1)
	assert.Equal(t, client.LockedParams{
		FillTiming:     "same_close",
		SlippageRate:   0.0005,
		CommissionRate: 0.0002,
	}, seen[0], "出网锁必须逐项等于策略 YAML 里的声明")

	// 结果里记录的是同一份锁，并且带策略版本与指纹。
	require.NotNil(t, result.Lock)
	assert.Equal(t, seen[0].FillTiming, result.Lock.FillTiming)
	assert.NotEmpty(t, result.Lock.StrategyVersion)
	assert.Len(t, result.Lock.Fingerprint, 64)

	// 参照系：同一个产物派生出的指纹必须与结果一致。
	resolved, err := yamlgen.ResolveExpression(yamlStr)
	require.NoError(t, err)
	expected, err := yamlgen.DeriveLock(resolved)
	require.NoError(t, err)
	assert.Equal(t, expected.Fingerprint, result.Lock.Fingerprint)
}

func TestPipeline_MissingFillTimingBlocksBeforeRequest(t *testing.T) {
	p := NewPipeline()
	runner := &lockRecordingRunner{}
	yamlStr := lockYAMLForPipeline("lock_missing",
		"  slippage_rate: 0.001\n  commission_rate: 0.0003\n")

	result, err := p.ExecuteFromYAML(context.Background(), yamlStr, runner)
	require.Error(t, err)
	require.NotNil(t, result)
	assert.Equal(t, StageFailed, result.Status)
	assert.Contains(t, err.Error(), "backtest.fill_timing", "必须点名缺哪个键")
	assert.Empty(t, runner.requests(), "缺声明时一个回测请求都不该发出去")
	assert.Nil(t, result.Lock, "没有声明就没有锁，不许留一份补出来的")
}

func TestPipeline_LockDriftRejectedAtCreation(t *testing.T) {
	p := NewPipeline()
	runner := &lockRecordingRunner{}
	name := "lock_drift_case"

	// 第一次：完整声明，正常出网。
	_, err := p.ExecuteFromYAML(context.Background(),
		lockYAMLForPipeline(name, pipelineFullLockBlock), runner)
	require.NoError(t, err)
	require.Len(t, runner.requests(), 1)

	// 第二次：策略内容一字未动，只把 fill_timing 从 next_open 改成 same_close。
	// 这正是「有人改了 YAML 的锁值」：策略版本不变、锁指纹变了。
	edited := lockYAMLForPipeline(name,
		"  fill_timing: same_close\n  slippage_rate: 0.001\n  commission_rate: 0.0003\n")
	result, err := p.ExecuteFromYAML(context.Background(), edited, runner)
	require.Error(t, err)
	require.NotNil(t, result)
	assert.Equal(t, StageFailed, result.Status)
	assert.True(t, errors.Is(err, client.ErrLockedParamsDrift),
		"同版本异锁必须按 drift 分类，不能当普通参数错误")
	assert.Equal(t, 1, len(runner.requests()), "drift 在创建期就拒，第二个请求不许发出去")
	assert.Nil(t, result.Lock, "被拒的声明不该记成一次有效的锁")
}

func TestPipeline_LockDriftAllowsNewStrategyVersion(t *testing.T) {
	// 反面对照：策略内容变了（表达式不同）⇒ 新版本，允许新口径。
	// 否则「换口径」会被永久锁死，正常的新策略试验也会被误判成 drift。
	p := NewPipeline()
	runner := &lockRecordingRunner{}

	yamlA := "strategy:\n  name: lock_version_bump\n  type: expression\n" +
		"backtest:\n  fill_timing: next_open\n  slippage_rate: 0.001\n  commission_rate: 0.0003\n" +
		"expression:\n  signal:\n    expression: \"cs_rank(close) > 0.8\"\n    action: buy\n    direction: long\n"
	_, err := p.ExecuteFromYAML(context.Background(), yamlA, runner)
	require.NoError(t, err)

	yamlB := "strategy:\n  name: lock_version_bump\n  type: expression\n" +
		"backtest:\n  fill_timing: same_close\n  slippage_rate: 0.001\n  commission_rate: 0.0003\n" +
		"expression:\n  signal:\n    expression: \"cs_rank(close) > 0.9\"\n    action: buy\n    direction: long\n"
	_, err = p.ExecuteFromYAML(context.Background(), yamlB, runner)
	require.NoError(t, err, "策略内容变了就是新版本，锁可以重新声明")

	require.Len(t, runner.requests(), 2)
	assert.Equal(t, "next_open", runner.requests()[0].FillTiming)
	assert.Equal(t, "same_close", runner.requests()[1].FillTiming)
}
