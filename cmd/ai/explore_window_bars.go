package main

// 窗口可用 bar 数 → lookback 搜索上界（EXPLORE-LOOKBACK-BAR-BOUND）。
//
// 背景：explore 的 TPE 搜索空间原先写死 5..250。窗口只有 58~60 根 bar 时，
// 采到超过窗口长度的 lookback 会让表达式（ts_pct_change(close, N) 要 N+1 根）
// 永远算不出非 NaN 值，信号整列为空 → 回测 `zero_trades`。zero_trades 本身
// 是合法的失败分类，但「必然 zero_trades」的搜索空间是在浪费尝试，且看起来
// 像数据/环境问题。
//
// 这里只做两件事：从 data 的交易日历数出窗口内真实的 bar 数；按默认模板的
// 最小 bar 余量把它折成 lookback 上界。窗口连最小 lookback 都支撑不了时
// 返回 ok=false，由 handler 显式拒绝启动 —— 不硬跑一轮注定零成交的探索。

import (
	"context"
	"fmt"

	yamlgen "tellurion-agent/pkg/ai/yaml"
)

const (
	// minLookbackDays / defaultLookbackMax 与探索请求的默认搜索空间一致
	//（StartExploreRequest 的 lookback_min / lookback_max 缺省值）。
	minLookbackDays    = 5
	defaultLookbackMax = 250
)

// deriveLookbackMax 返回窗口可用 `bars` 根 bar 能支撑的 lookback 上界。
//
// 上界 = bars - 默认模板最小余量（yamlgen.LookbackBarMargin）；调用方给的
// requested 更小时取更小者（requested <= 0 视为默认 250）。窗口短到连最小
// lookback 都放不下时返回 (0, false)，调用方必须显式降级而不是继续跑。
func deriveLookbackMax(bars, requested int) (int, bool) {
	if bars <= 0 {
		return 0, false
	}
	bound := bars - yamlgen.LookbackBarMargin
	if bound < minLookbackDays {
		return 0, false
	}
	if requested > 0 && requested < bound {
		bound = requested
	}
	return bound, true
}

// windowBarsSource 给出回测窗口内实际可用的 bar 数。*calendarWindowBars 是
// 生产实现；单测注入替身即可，不必起 data-service。
type windowBarsSource interface {
	WindowBars(ctx context.Context, startDate, endDate string) (int, error)
}

// tradingCalendarClient 是 data 交易日历读面的窄接口。
// *builtin.DataSourceClient 满足它 —— 与成分股读取同一条匿名只读通道。
type tradingCalendarClient interface {
	TradingCalendar(ctx context.Context, startDate, endDate string) ([]string, error)
}

// calendarWindowBars 用交易日历的返回长度作为窗口可用 bar 数。
type calendarWindowBars struct {
	cal tradingCalendarClient
}

// newCalendarWindowBars 构造日历读面。nil cal 是装配错误，fail loud ——
// 一个没有读面的计数器只会在运行期变成「bar 数恒为 0」。
func newCalendarWindowBars(cal tradingCalendarClient) *calendarWindowBars {
	if cal == nil {
		panic("cmd/ai: newCalendarWindowBars called with nil trading calendar client")
	}
	return &calendarWindowBars{cal: cal}
}

// WindowBars 返回 [startDate, endDate] 内交易日数量。
func (c *calendarWindowBars) WindowBars(ctx context.Context, startDate, endDate string) (int, error) {
	days, err := c.cal.TradingCalendar(ctx, startDate, endDate)
	if err != nil {
		return 0, fmt.Errorf("读取交易日历 [%s, %s] 失败: %w", startDate, endDate, err)
	}
	return len(days), nil
}
