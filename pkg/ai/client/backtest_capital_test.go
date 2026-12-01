package client

// 本金（initial_capital）口径（CORE-AGENT-BACKTEST-INITIAL-CAPITAL-DRIFT）。
//
// core 自 AD-3 起把本金改成**必填**（未填与 0 都拒，不再兜 1e6）。本仓的对策是
// 两半，缺一不可：
//  1. 线上形状必须带这个键 —— 出网体的 initial_capital 存在且为正有限值；
//  2. 来源必须单一 —— 只由 pipeline 从 YAML 的 backtest.initial_capital 经
//     client.WithInitialCapital 下传，本包不代填、也不接受「缺了就按 1e6」。
//
// 本文件钉住这两半。判据取「出网体的原文键值」而不是「结构体字段」：结构体
// 有字段但 tag 写了 omitempty，请求里照样没有这一项，那正是 AD-3 之前的形态。

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-agent/pkg/ai/diag"
)

// testCapital 是单元测试里**显式声明**的本金。
//
// 用例自己给值，不靠任何默认值 —— 它同时是「本金只能来自声明」这条规则的
// 示范：测试也是一个调用点，调用点必须把值说清楚。
const testCapital = 1_000_000

// TestRunBacktest_SendsInitialCapital 钉住正向形状：出网体里必须有这个键，
// 且值就是调用方声明的那一个（1e6 与 250000 各验一次，防止「碰巧等于默认值」）。
func TestRunBacktest_SendsInitialCapital(t *testing.T) {
	for _, capital := range []float64{1_000_000, 250_000} {
		stub, c := newStub(t, completedFlatBody)
		_, err := c.RunBacktest(context.Background(), BacktestRequest{
			Strategy:       "expression_template",
			StockPool:      []string{"600000.SH"},
			StartDate:      "2024-01-01",
			EndDate:        "2024-06-01",
			InitialCapital: capital,
		})
		require.NoError(t, err)

		var body map[string]any
		require.NoError(t, json.Unmarshal(stub.lastRequest(t).Body, &body))
		raw, ok := body["initial_capital"]
		require.True(t, ok, "出网体必须带 initial_capital（AD-3 起 core 必填）：%s", stub.lastRequest(t).Body)
		assert.Equal(t, capital, raw, "本金必须原样透传，不许被改写")
	}
}

// TestRunBacktest_RefusesInvalidInitialCapital 是**出网闸门**的负面腿：
// 缺声明（0）/ 负数 / NaN / +Inf 一律在发请求之前拒绝，且错误能按
// ErrInitialCapitalInvalid 分类、点名字段与唯一合法来源。
//
// 「一次请求都不发」是这条用例的重点：发出去只会换回 core 的 400，并把
// 「本仓没声明本金」记成「core 拒绝了这次运行」。
func TestRunBacktest_RefusesInvalidInitialCapital(t *testing.T) {
	cases := []struct {
		name    string
		capital float64
	}{
		{name: "未声明（零值）", capital: 0},
		{name: "负数", capital: -1},
		{name: "NaN", capital: math.NaN()},
		{name: "正无穷", capital: math.Inf(1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub, c := newStub(t, completedFlatBody)
			outcome, err := c.RunBacktest(context.Background(), BacktestRequest{
				Strategy:       "expression_template",
				StartDate:      "2024-01-01",
				EndDate:        "2024-06-01",
				InitialCapital: tc.capital,
			})
			require.Error(t, err)
			assert.Nil(t, outcome, "闸门拒绝时没有可解的响应")
			assert.True(t, errors.Is(err, ErrInitialCapitalInvalid),
				"必须能按 ErrInitialCapitalInvalid 分类：%v", err)
			assert.False(t, errors.Is(err, ErrBacktestRejected),
				"请求没发出去，不能冒充 core 的 4xx：%v", err)
			assert.Equal(t, 0, stub.hits(), "本金不合法时一次请求都不许发出")
			assert.Contains(t, err.Error(), "initial_capital", "错误要点名字段")
			assert.Contains(t, err.Error(), "backtest.initial_capital",
				"错误要点名唯一合法来源（YAML 的 backtest.initial_capital）：%v", err)
			assert.NoError(t, diag.Validate(err), "拒绝必须是三要素错误")
		})
	}
}

// TestInitialCapital_CarrierRoundTrip 钉住运行期声明通道本身：
// 有声明时取出原值，没声明时 ok=false（而不是 0,true —— 那会把「没声明」
// 伪装成「声明了 0」）。
func TestInitialCapital_CarrierRoundTrip(t *testing.T) {
	ctx := WithInitialCapital(context.Background(), 500_000)
	capital, ok := InitialCapitalFromContext(ctx)
	assert.True(t, ok)
	assert.Equal(t, 500_000.0, capital)

	capital, ok = InitialCapitalFromContext(context.Background())
	assert.False(t, ok, "没有声明时不能被读成「声明了 0」")
	assert.Zero(t, capital)

	capital, ok = InitialCapitalFromContext(nil)
	assert.False(t, ok)
	assert.Zero(t, capital)
}

// TestInitialCapital_NoDefaultOnTheWire 钉住「不代填」的线上证据：
// 结构体的零值序列化后仍然是这个键（值为 0），而不是被 omitempty 吃掉。
//
// 为什么重要：`omitempty` 会让「没声明」在线上变成「没有这个键」，core 的报错
// 就从「你给了 0」漂成「你没给」，两边对不上；而客户端闸门靠字段值判定，
// 也要让缺声明这件事在线上可见。
func TestInitialCapital_NoDefaultOnTheWire(t *testing.T) {
	raw, err := json.Marshal(BacktestRequest{Strategy: "s"})
	require.NoError(t, err)
	assert.True(t, strings.Contains(string(raw), `"initial_capital":0`),
		"initial_capital 不得带 omitempty：%s", raw)
}
