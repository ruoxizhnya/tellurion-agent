package main

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai/client"
)

// TestHTTPBacktestRunner_AlwaysSendsInitialCapital 钉住 core AD-3 的硬要求：
// `initial_capital` 必填（未填与显式 0 都 400）。legacy 轮次没有冻结值，
// 发出去的必须是部署默认，而不是「不发让 core 自己猜」。
func TestHTTPBacktestRunner_AlwaysSendsInitialCapital(t *testing.T) {
	stub, runner := newRunnerStub(t, runnerCompletedBody)

	_, err := runner.RunBacktest(context.Background(), "momentum",
		[]string{"csi300"}, "2026-10-30", "2026-11-13")
	require.NoError(t, err)

	require.Len(t, stub.reqs, 1)
	assert.Equal(t, float64(DefaultInitialCapital), stub.reqs[0]["initial_capital"],
		"未声明本金时必须发部署默认（1e6），不得缺键或发 0")
}

// TestHTTPBacktestRunner_FrozenCapitalFromContextWins：协议轮次的冻结本金
// 必须压过部署默认 —— 冻结口径是重放唯一来源。
func TestHTTPBacktestRunner_FrozenCapitalFromContextWins(t *testing.T) {
	stub, runner := newRunnerStub(t, runnerCompletedBody)

	ctx := client.WithInitialCapitalInContext(context.Background(), 2_500_000)
	_, err := runner.RunBacktest(ctx, "momentum",
		[]string{"csi300"}, "2026-10-30", "2026-11-13")
	require.NoError(t, err)

	require.Len(t, stub.reqs, 1)
	assert.Equal(t, float64(2_500_000), stub.reqs[0]["initial_capital"])
}

// TestHTTPBacktestRunner_ConfiguredDefaultIsUsed：装配期覆盖的部署默认必须生效，
// 且非正数覆盖被忽略（否则会把 0 发给 core 换一个 400）。
func TestHTTPBacktestRunner_ConfiguredDefaultIsUsed(t *testing.T) {
	stub, _ := newRunnerStub(t, runnerCompletedBody)
	runner := NewHTTPBacktestRunner(
		client.NewBacktestClient(stub.url, client.WithInsecureLoopback()),
		NewStockPoolResolver(&fakeConstituentSource{}),
		WithDefaultInitialCapital(500_000),
		WithDefaultInitialCapital(0), // 非正数：忽略
	)

	_, err := runner.RunBacktest(context.Background(), "momentum",
		[]string{"600000.SH"}, "2026-10-30", "2026-11-13")
	require.NoError(t, err)

	require.Len(t, stub.reqs, 1)
	assert.Equal(t, float64(500_000), stub.reqs[0]["initial_capital"])
}

// TestHTTPBacktestRunner_InvalidContextCapitalFallsBack：ctx 里声明 0 / 负数
// 等于「调用方写错了」，但它不能把一个必然 400 的 0 发出去 —— 回落到部署默认，
// 并由 client 侧的判据（WithInitialCapitalInContext 忽略非正数）保证语义可分。
func TestHTTPBacktestRunner_InvalidContextCapitalFallsBack(t *testing.T) {
	stub, runner := newRunnerStub(t, runnerCompletedBody)

	ctx := client.WithInitialCapitalInContext(context.Background(), 0)
	_, err := runner.RunBacktest(ctx, "momentum",
		[]string{"csi300"}, "2026-10-30", "2026-11-13")
	require.NoError(t, err)

	require.Len(t, stub.reqs, 1)
	assert.Equal(t, float64(DefaultInitialCapital), stub.reqs[0]["initial_capital"],
		"ctx 里的非正数不得被当成声明值发出去")
}

// TestHTTPBacktestRunner_FrozenLockFromContext：协议轮次冻结的成交时点 / 滑点 /
// 佣金必须原样声明成 locked_params —— core 没有这个块就 400 params_unlocked，
// 而「冻结」不能只冻一半（本金冻了、口径让 core 拿部署配置去顶）。
func TestHTTPBacktestRunner_FrozenLockFromContext(t *testing.T) {
	stub, runner := newRunnerStub(t, runnerCompletedBody)

	ctx := client.WithLockedParamsInContext(context.Background(), client.LockedParams{
		FillTiming: "next_open", SlippageRate: 0.001, CommissionRate: 0.0003,
	})
	_, err := runner.RunBacktest(ctx, "momentum",
		[]string{"csi300"}, "2026-10-30", "2026-11-13")
	require.NoError(t, err)

	require.Len(t, stub.reqs, 1)
	lock, ok := stub.reqs[0]["locked_params"].(map[string]any)
	require.True(t, ok, "协议冻结口径必须以 locked_params 发出：%+v", stub.reqs[0])
	assert.Equal(t, "next_open", lock["fill_timing"])
	assert.Equal(t, 0.001, lock["slippage_rate"])
	assert.Equal(t, 0.0003, lock["commission_rate"])
}

// TestHTTPBacktestRunner_ExplicitLockBeatsContext：技能显式声明的锁优先于 ctx。
func TestHTTPBacktestRunner_ExplicitLockBeatsContext(t *testing.T) {
	stub, runner := newRunnerStub(t, runnerCompletedBody)

	ctx := client.WithLockedParamsInContext(context.Background(), client.LockedParams{
		FillTiming: "next_open", SlippageRate: 0.001, CommissionRate: 0.0003,
	})
	_, err := runner.RunBacktestWithLockedParams(ctx, "momentum",
		[]string{"csi300"}, "2026-10-30", "2026-11-13",
		client.LockedParams{FillTiming: "same_close", SlippageRate: 0.002, CommissionRate: 0.0005})
	require.NoError(t, err)

	require.Len(t, stub.reqs, 1)
	lock, ok := stub.reqs[0]["locked_params"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "same_close", lock["fill_timing"], "显式锁必须压过 ctx 里的冻结值")
	assert.Equal(t, 0.002, lock["slippage_rate"])
}

// TestHTTPBacktestRunner_NoLockIsNotFabricated：既没有显式锁也没有 ctx 冻结值时，
// **不许**代填一份锁。缺锁是 core 的 400 params_unlocked（可见失败），
// 自述一份锁会把「没锁」伪装成「锁了」。
func TestHTTPBacktestRunner_NoLockIsNotFabricated(t *testing.T) {
	stub, runner := newRunnerStub(t, runnerCompletedBody)

	_, err := runner.RunBacktest(context.Background(), "momentum",
		[]string{"csi300"}, "2026-10-30", "2026-11-13")
	require.NoError(t, err)

	require.Len(t, stub.reqs, 1)
	_, has := stub.reqs[0]["locked_params"]
	assert.False(t, has, "没有声明锁时不得发出 locked_params")
}
