package main

// EXPLORE-LOOKBACK-BAR-BOUND：探索的 lookback 搜索上界必须按窗口实际可用的
// bar 数派生，而不是写死 5..250。
//
// 实测证据（csi300 + 2024 按季度、max_tries=1、10 轮）：季度窗口只有 58~60
// 根 bar；lookback 采到 90/113/117/178/181 的 6 轮全部是同一类
// `backtest produced an invalid run: zero_trades`。表达式 ts_pct_change(close,N)
// 要 N+1 根才有非 NaN 值，N 超过窗口长度时信号整列为空 —— 这不是数据/环境
// 失败，是搜索空间把必然失败的参数当成了候选。
//
// 本组测试钉四件事：
//  1. 上界按 bar 数派生（含默认模板最小余量）；
//  2. 边界：恰好等于 bar 数时如何取舍、lookback 为 0/负数如何兜底；
//  3. 窗口过短无法出信号时**显式拒绝**，不硬跑一轮注定 zero_trades；
//  4. bar 数读不到时 fail loud，不静默退回 250。

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeWindowBars 顶替 data 的交易日历读面。bars 就是该窗口实际可用的 bar 数。
type fakeWindowBars struct {
	bars int
	err  error

	calls int
	start string
	end   string
}

func (f *fakeWindowBars) WindowBars(_ context.Context, startDate, endDate string) (int, error) {
	f.calls++
	f.start, f.end = startDate, endDate
	if f.err != nil {
		return 0, f.err
	}
	return f.bars, nil
}

// TestDeriveLookbackMax 是派生公式的纯函数腿：上界 = bars - 模板最小余量，
// 且不超过调用方给的上界；连最小 lookback 都撑不住的窗口返回 ok=false。
func TestDeriveLookbackMax(t *testing.T) {
	cases := []struct {
		name      string
		bars      int
		requested int
		want      int
		wantOK    bool
	}{
		{"季度 58 根 → 上界 57", 58, 250, 57, true},
		{"调用方上界更小时取更小者", 58, 10, 10, true},
		{"调用方上界为 0 时按默认 250 再收敛", 58, 0, 57, true},
		{"请求上界恰好等于 bar 数仍需扣余量", 58, 58, 57, true},
		{"恰好 6 根 → 最小 lookback 5 可跑", 6, 250, 5, true},
		{"窗口 5 根撑不住最小 lookback", 5, 250, 0, false},
		{"零 bar", 0, 250, 0, false},
		{"负 bar", -3, 250, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := deriveLookbackMax(tc.bars, tc.requested)
			assert.Equal(t, tc.wantOK, ok)
			assert.Equal(t, tc.want, got)
		})
	}
}

// TestExploreStart_ReportsDerivedLookbackBound：启动响应必须把实际生效的
// 搜索区间与窗口 bar 数回显出来 —— 派生结果不该只躺在内存里。
func TestExploreStart_ReportsDerivedLookbackBound(t *testing.T) {
	src := &fakeWindowBars{bars: 58}
	h := NewExploreHandler(&fakeExploreRunner{}, nil)
	h.windowBars = src
	r := newExploreRouter(h)

	w := postJSON(r, "/api/explore/runs", `{"description":"做一个动量策略","max_tries":1,
		"start_date":"2024-01-01","end_date":"2024-03-29","seed":7}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, float64(5), resp["lookback_min"])
	assert.Equal(t, float64(57), resp["lookback_max"], "58 根 bar 减默认模板余量 1 根")
	assert.Equal(t, float64(58), resp["window_bars"])
	assert.Equal(t, "2024-01-01", src.start)
	assert.Equal(t, "2024-03-29", src.end)

	runID, _ := resp["run_id"].(string)
	require.NotEmpty(t, runID)
	waitDone(t, r, runID)
}

// TestExploreStart_SampledLookbacksStayWithinDerivedBound：真正喂给提议器的
// 空间要是收敛后的那个 —— 每次采到的 lookback 都不得越过上界。
func TestExploreStart_SampledLookbacksStayWithinDerivedBound(t *testing.T) {
	src := &fakeWindowBars{bars: 58}
	h := NewExploreHandler(&fakeExploreRunner{}, nil)
	h.windowBars = src
	r := newExploreRouter(h)

	runID := startRun(t, r, `{"description":"做一个动量策略","max_tries":20,
		"start_date":"2024-01-01","end_date":"2024-03-29","seed":20240101}`)
	st := waitDone(t, r, runID)
	require.Len(t, st.Attempts, 20)

	maxSeen := 0
	for i, a := range st.Attempts {
		lb, ok := a.Params["lookback_days"].(float64)
		require.Truef(t, ok, "第 %d 次没有 lookback_days 参数: %v", i, a.Params)
		assert.GreaterOrEqual(t, lb, float64(5), "第 %d 次越过下界", i)
		assert.LessOrEqual(t, lb, float64(57), "第 %d 次越过窗口能支撑的上界", i)
		if int(lb) > maxSeen {
			maxSeen = int(lb)
		}
	}
	// 上界不是把空间整体压到 24 以内：20 次采样里应出现更大的值。
	assert.Greater(t, maxSeen, 24, "采样应能到达新上界附近，而不是被额外压小")
}

// TestExploreStart_ExactlyBarCountBoundary：边界口径 —— 窗口 bar 数减余量
// 恰好等于最小 lookback 时可以跑（上界=5）；再少一根就显式拒绝。
func TestExploreStart_ExactlyBarCountBoundary(t *testing.T) {
	t.Run("6 根 bar 恰好支撑最小 lookback", func(t *testing.T) {
		src := &fakeWindowBars{bars: 6}
		h := NewExploreHandler(&fakeExploreRunner{}, nil)
		h.windowBars = src
		r := newExploreRouter(h)

		w := postJSON(r, "/api/explore/runs", `{"description":"做一个动量策略","max_tries":1,
			"start_date":"2024-01-02","end_date":"2024-01-09","seed":7}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var resp map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		assert.Equal(t, float64(5), resp["lookback_max"])
		runID, _ := resp["run_id"].(string)
		require.NotEmpty(t, runID)
		waitDone(t, r, runID)
	})

	t.Run("5 根 bar 显式拒绝", func(t *testing.T) {
		runner := &fakeExploreRunner{}
		h := NewExploreHandler(runner, nil)
		h.windowBars = &fakeWindowBars{bars: 5}
		r := newExploreRouter(h)

		w := postJSON(r, "/api/explore/runs", `{"description":"做一个动量策略","max_tries":1,
			"start_date":"2024-01-02","end_date":"2024-01-08","seed":7}`)
		assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
		assert.Empty(t, runner.seen(), "窗口过短时不得启动任何尝试")
	})
}

// TestExploreStart_UserLookbackMinAboveDerivedBoundIsRejected：调用方显式要的
// 下界如果已经超过窗口能支撑的上界，不能悄悄压回去 —— 那会把「我要 10 起试」
// 变成「其实在试 5」，参数语义被改写。
func TestExploreStart_UserLookbackMinAboveDerivedBoundIsRejected(t *testing.T) {
	runner := &fakeExploreRunner{}
	h := NewExploreHandler(runner, nil)
	h.windowBars = &fakeWindowBars{bars: 6}
	r := newExploreRouter(h)

	w := postJSON(r, "/api/explore/runs", `{"description":"做一个动量策略","max_tries":1,
		"start_date":"2024-01-02","end_date":"2024-01-09",
		"lookback_min":10,"lookback_max":20}`)
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Empty(t, runner.seen())
}

// TestExploreStart_LookbackZeroOrNegativeFallsBackToFloors：0/负数不是合法窗口，
// 但也不能让它污染表达式；按既有口径退回 5 / 默认上界，再按窗口收敛。
func TestExploreStart_LookbackZeroOrNegativeFallsBackToFloors(t *testing.T) {
	for _, body := range []string{
		`{"description":"做一个动量策略","max_tries":1,"start_date":"2024-01-01","end_date":"2024-03-29","lookback_min":0,"lookback_max":0,"seed":7}`,
		`{"description":"做一个动量策略","max_tries":1,"start_date":"2024-01-01","end_date":"2024-03-29","lookback_min":-5,"lookback_max":-1,"seed":7}`,
	} {
		src := &fakeWindowBars{bars: 58}
		h := NewExploreHandler(&fakeExploreRunner{}, nil)
		h.windowBars = src
		r := newExploreRouter(h)

		w := postJSON(r, "/api/explore/runs", body)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var resp map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		assert.Equal(t, float64(5), resp["lookback_min"], "负数/0 下界退回 5")
		assert.Equal(t, float64(57), resp["lookback_max"], "上界仍按窗口收敛")
		runID, _ := resp["run_id"].(string)
		require.NotEmpty(t, runID)
		waitDone(t, r, runID)
	}
}

// TestExploreStart_WindowBarsFailureFailsLoud：读不到窗口 bar 数时拒绝启动，
// 不静默退回 250 —— 退回 250 正是这条缺陷的原始形态。
func TestExploreStart_WindowBarsFailureFailsLoud(t *testing.T) {
	runner := &fakeExploreRunner{}
	h := NewExploreHandler(runner, nil)
	h.windowBars = &fakeWindowBars{err: errors.New("data-service: HTTP 503")}
	r := newExploreRouter(h)

	w := postJSON(r, "/api/explore/runs", `{"description":"做一个动量策略","max_tries":1,
		"start_date":"2024-01-01","end_date":"2024-03-29"}`)
	assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	assert.True(t, strings.Contains(w.Body.String(), "bar"),
		"错误要说清是「窗口可用 bar 数」读不到: %s", w.Body.String())
	assert.Empty(t, runner.seen())
}

// TestExploreStart_MissingWindowBarsSourceFailsLoud：装配缺失同样是 fail loud。
func TestExploreStart_MissingWindowBarsSourceFailsLoud(t *testing.T) {
	runner := &fakeExploreRunner{}
	h := NewExploreHandler(runner, nil) // windowBars 为空
	r := newExploreRouter(h)

	w := postJSON(r, "/api/explore/runs", `{"description":"做一个动量策略","max_tries":1,
		"start_date":"2024-01-01","end_date":"2024-03-29"}`)
	assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	assert.Empty(t, runner.seen())
}

// TestExploreStart_NoRangeKeepsStaticSpace：不传区间时用 YAML 默认区间
// （2020..2024，远超 250 根），派生腿不触发，沿用既有 5..250 —— 不改默认行为。
func TestExploreStart_NoRangeKeepsStaticSpace(t *testing.T) {
	src := &fakeWindowBars{bars: 58}
	h := NewExploreHandler(&fakeExploreRunner{}, nil)
	h.windowBars = src
	r := newExploreRouter(h)

	w := postJSON(r, "/api/explore/runs", `{"description":"做一个动量策略","max_tries":1,"seed":7}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, float64(5), resp["lookback_min"])
	assert.Equal(t, float64(250), resp["lookback_max"])
	assert.Equal(t, float64(0), resp["window_bars"])
	assert.Zero(t, src.calls, "没有显式区间时不该去查日历")

	runID, _ := resp["run_id"].(string)
	require.NotEmpty(t, runID)
	waitDone(t, r, runID)
}

// TestCalendarWindowBars_CountsTradingDays：bar 数就是交易日历的返回长度；
// 空日历是 0（由派生腿判成不可跑），不在这里粉饰成 1。
func TestCalendarWindowBars_CountsTradingDays(t *testing.T) {
	cal := &fakeCalendarClient{}
	src := newCalendarWindowBars(cal)

	bars, err := src.WindowBars(context.Background(), "2024-01-01", "2024-01-03")
	require.NoError(t, err)
	assert.Equal(t, 0, bars)

	cal.days = []string{"2024-01-02", "2024-01-03", "2024-01-04"}
	bars, err = src.WindowBars(context.Background(), "2024-01-01", "2024-01-05")
	require.NoError(t, err)
	assert.Equal(t, 3, bars)
	assert.Equal(t, "2024-01-01", cal.start)
	assert.Equal(t, "2024-01-05", cal.end)
}

// TestCalendarWindowBars_PropagatesError：读面失败必须原样带出来，让 handler
// 能 503 —— 吞掉错误就会退回一个编出来的 bar 数。
func TestCalendarWindowBars_PropagatesError(t *testing.T) {
	src := newCalendarWindowBars(&fakeCalendarClient{err: errors.New("data-service: HTTP 503")})

	_, err := src.WindowBars(context.Background(), "2024-01-01", "2024-01-05")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "交易日历")
	assert.Contains(t, err.Error(), "2024-01-01")
}

// TestNewCalendarWindowBars_NilPanics：装配期漏传读面是编程错误，启动即炸；
// 留到运行期只会变成「bar 数恒为 0」的假象。
func TestNewCalendarWindowBars_NilPanics(t *testing.T) {
	assert.Panics(t, func() { newCalendarWindowBars(nil) })
}

// fakeCalendarClient 只实现 calendarWindowBars 依赖的读面。
type fakeCalendarClient struct {
	days  []string
	err   error
	start string
	end   string
}

func (f *fakeCalendarClient) TradingCalendar(_ context.Context, startDate, endDate string) ([]string, error) {
	f.start, f.end = startDate, endDate
	if f.err != nil {
		return nil, f.err
	}
	return f.days, nil
}
