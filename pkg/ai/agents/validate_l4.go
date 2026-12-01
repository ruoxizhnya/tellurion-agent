package agents

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"tellurion-agent/pkg/ai/client"
	"tellurion-agent/pkg/ai/search"
)

// P1-12 (ODR-013 Sprint 6): L4 walk-forward validation.
//
// The original validateL4 (validate.go:255-261) was a stub that warned
// "L4 validation requires walk-forward integration" — a real Phase 4 P0
// fail-gate. This file replaces the stub with an actual walk-forward
// loop driven by the search.WalkForwardValidator and a pluggable
// BacktestRunner (default: HTTP BacktestClient).
//
// Fail-gate contract (Sprint 6 P1-12 acceptance):
//   - For at least one walk-forward window:
//       trainMetrics := runner.RunBacktest(formula, ISRange)
//       testMetrics  := runner.RunBacktest(formula, OOSRange)
//   - SharpeGap := (ISSharpe - OOSSharpe) / max(ISSharpe, epsilon)
//   - If SharpeGap > l4Cfg.SharpeGapLimit  →  ValidationResult.Passed = false
//   - OverfitRisk = "low" | "medium" | "high" (search.assessOverfitRisk)
//
// The fail-gate is intentionally conservative (default gap limit 0.30)
// so a strategy with suspicious in-sample / out-of-sample divergence
// is rejected before being promoted to Phase 4's next stage.

// Default L4 walk-forward date window. Matches validateL3's
// 2023-01-01..2024-01-01 OOS slice and adds a 2-year IS slice so
// the gap has a meaningful sample size.
const (
	l4DefaultISStart  = "2021-01-01"
	l4DefaultISOOSplt = "2023-01-01"
	l4DefaultOOSEnd   = "2024-01-01"
	l4DefaultGapLimit = 0.30
)

// L4Config configures the L4 walk-forward window, the gap-limit
// fail-gate, and whether to run multiple step-forward windows or a
// single IS/OOS split.
//
// Zero values fall back to the package defaults (see consts above).
type L4Config struct {
	// ISStart is the inclusive start date of the in-sample window.
	ISStart string
	// ISOOSplit is the date that splits in-sample from out-of-sample.
	// IS range = [ISStart, ISOOSplit); OOS range = [ISOOSplit, OOSEnd].
	ISOOSplit string
	// OOSEnd is the inclusive end date of the out-of-sample window.
	OOSEnd string
	// StockPool is the symbol set to backtest. nil → small default.
	StockPool []string
	// SharpeGapLimit is the maximum allowed
	//   |ISSharpe - OOSSharpe| / |ISSharpe|
	// before L4 marks the factor as failed. 0 → 0.30.
	SharpeGapLimit float64
	// StepSizeDays, if > 0, enables multi-window walk-forward:
	// train on [ISStart, ISStart+trainDays] and test on the next
	// StepSizeDays, then slide forward by StepSizeDays and repeat.
	// 0 → single IS/OOS split.
	StepSizeDays int
	// MinTrainDays sets the validator's minTrainSize (default 252).
	// Only consulted when StepSizeDays == 0 (single window).
	MinTrainDays int
	// MinTestDays sets the validator's minTestSize (default 63).
	MinTestDays int
}

// BacktestRunner is the minimum surface validateL4 needs from a
// backtest engine. *client.BacktestClient satisfies this via
// NewHTTPBacktestRunner; tests inject mock runners.
type BacktestRunner interface {
	RunBacktest(ctx context.Context, formula string, stockPool []string, startDate, endDate string) (BacktestMetrics, error)
}

// LockedBacktestRunner 是 BacktestRunner 的带锁扩展（V-40.P2 校验腿）。
//
// 校验回测必须带 `locked_params`（core 不带就 400 `params_unlocked`）。
// 只实现 BacktestRunner 的执行体发不出锁，L4 会 fail-closed 拒绝，而不是
// 发一个裸请求去换固定 400 —— 那等于把 agent 自己的自检回路关掉。
type LockedBacktestRunner interface {
	BacktestRunner
	RunBacktestWithLockedParams(
		ctx context.Context,
		formula string,
		stockPool []string,
		startDate, endDate string,
		locked client.LockedParams,
	) (BacktestMetrics, error)
}

// BacktestMetrics is the L4-relevant subset of domain.BacktestResult.
// Kept narrow so mocks are trivial.
type BacktestMetrics struct {
	Sharpe float64
	Return float64
}

// httpBacktestRunner adapts *client.BacktestClient to BacktestRunner.
type httpBacktestRunner struct {
	c *client.BacktestClient
}

// NewHTTPBacktestRunner wraps a BacktestClient so it satisfies
// BacktestRunner. Pass nil for the in-process / no-network case.
func NewHTTPBacktestRunner(c *client.BacktestClient) BacktestRunner {
	if c == nil {
		return nil
	}
	return &httpBacktestRunner{c: c}
}

func (r *httpBacktestRunner) RunBacktest(ctx context.Context, formula string, stockPool []string, startDate, endDate string) (BacktestMetrics, error) {
	// 本金（AD-3）：只搬运调用方声明的值（见 client.WithInitialCapital），
	// 本层不补默认值。
	initialCapital, _ := client.InitialCapitalFromContext(ctx)
	outcome, err := r.c.RunBacktest(ctx, client.BacktestRequest{
		Strategy:       formula,
		StockPool:      stockPool,
		StartDate:      startDate,
		EndDate:        endDate,
		InitialCapital: initialCapital,
	})
	if err != nil {
		return BacktestMetrics{}, err
	}
	return backtestMetricsFromOutcome(outcome)
}

// RunBacktestWithLockedParams 是 L4 实际走的路径：锁值来自被校验对象的声明，
// 逐项原样下发，本层不补默认值。
func (r *httpBacktestRunner) RunBacktestWithLockedParams(
	ctx context.Context,
	formula string,
	stockPool []string,
	startDate, endDate string,
	locked client.LockedParams,
) (BacktestMetrics, error) {
	initialCapital, _ := client.InitialCapitalFromContext(ctx)
	outcome, err := r.c.RunBacktest(ctx, client.BacktestRequest{
		Strategy:       formula,
		StockPool:      stockPool,
		StartDate:      startDate,
		EndDate:        endDate,
		InitialCapital: initialCapital,
		LockedParams:   &locked,
	})
	if err != nil {
		return BacktestMetrics{}, err
	}
	return backtestMetricsFromOutcome(outcome)
}

// backtestMetricsFromOutcome 把「拿到了响应」的结果解成 L4 指标。
//
// invalid 不是故障，但 L4 这个通道只有 (metrics, error) 两个位置：把它塞成
// 「成功 + 零指标」会让 walk-forward 把一个无效窗口当成「夏普正好为 0 的正常窗口」
// 打分。所以这里报错中止（runErr 是粘性的，整段搜索停下来）。
// 代价如实登记：要做「逐窗口的 invalid 仍可解释地参与评分」得动 BacktestRunner
// 接口，那超出本单 ④（BacktestMetrics 只做最小解包适配）。
func backtestMetricsFromOutcome(outcome *client.BacktestOutcome) (BacktestMetrics, error) {
	if !outcome.Succeeded() {
		return BacktestMetrics{}, fmt.Errorf(
			"backtest 判为无效（status=%s, invalid_reasons=%v）", outcome.Status, outcome.InvalidReasons())
	}
	return toBacktestMetrics(outcome.Result), nil
}

func toBacktestMetrics(r *domain.BacktestResult) BacktestMetrics {
	if r == nil {
		return BacktestMetrics{}
	}
	return BacktestMetrics{Sharpe: r.SharpeRatio, Return: r.TotalReturn}
}

// l4DefaultStockPool is used when L4Config.StockPool is nil.
// Kept small so the default walk-forward completes in seconds.
var l4DefaultStockPool = []string{"AAPL", "GOOGL", "MSFT"}

// applyL4Defaults fills zero-valued L4Config fields with the package
// defaults. Operates on a value copy so caller's config is untouched.
func applyL4Defaults(cfg L4Config) L4Config {
	if cfg.ISStart == "" {
		cfg.ISStart = l4DefaultISStart
	}
	if cfg.ISOOSplit == "" {
		cfg.ISOOSplit = l4DefaultISOOSplt
	}
	if cfg.OOSEnd == "" {
		cfg.OOSEnd = l4DefaultOOSEnd
	}
	if cfg.StockPool == nil {
		cfg.StockPool = l4DefaultStockPool
	}
	if cfg.SharpeGapLimit == 0 {
		cfg.SharpeGapLimit = l4DefaultGapLimit
	}
	if cfg.MinTrainDays == 0 {
		cfg.MinTrainDays = 252
	}
	if cfg.MinTestDays == 0 {
		cfg.MinTestDays = 63
	}
	return cfg
}

// runWalkForward is the P1-12 implementation: it dispatches to
// search.WalkForwardValidator.Validate (single window) or
// ValidateMultipleWindows (step-forward), translating the
// index-based train/test callbacks into date-range backtest calls
// via the injected BacktestRunner.
//
// Result fields populated on out (when err == nil):
//   - ISSharpe, OOSSharpe, SharpeGap, Robustness, OverfitRisk
func (a *ValidateAgent) runWalkForward(ctx context.Context, formula string, cfg L4Config, locked *client.LockedParams) (out L4WalkForwardOutcome, err error) {
	cfg = applyL4Defaults(cfg)

	// V-40.P2：L4 的每个窗口都是一次真实回测，必须带锁。锁只能来自被校验
	// 对象的声明（validateL4 已解析好传进来），本函数不代填。
	if locked == nil {
		return out, fmt.Errorf("L4 walk-forward 没有锁定声明：无法在带锁口径下校验（V-40.P2）")
	}
	lockedRunner, ok := a.btRunner.(LockedBacktestRunner)
	if !ok {
		return out, fmt.Errorf(
			"BacktestRunner %T 不支持 RunBacktestWithLockedParams：带锁口径无法下发，拒绝执行（V-40.P2）", a.btRunner)
	}

	// Convert date ranges to integer day counts. WalkForwardValidator
	// is index-based; we map [0..totalDays] to [ISStart..OOSEnd].
	isStart, err := time.Parse("2006-01-02", cfg.ISStart)
	if err != nil {
		return out, fmt.Errorf("invalid ISStart %q: %w", cfg.ISStart, err)
	}
	split, err := time.Parse("2006-01-02", cfg.ISOOSplit)
	if err != nil {
		return out, fmt.Errorf("invalid ISOOSplit %q: %w", cfg.ISOOSplit, err)
	}
	oosEnd, err := time.Parse("2006-01-02", cfg.OOSEnd)
	if err != nil {
		return out, fmt.Errorf("invalid OOSEnd %q: %w", cfg.OOSEnd, err)
	}
	if !split.After(isStart) {
		return out, fmt.Errorf("ISOOSplit %s must be after ISStart %s", cfg.ISOOSplit, cfg.ISStart)
	}
	if !oosEnd.After(split) {
		return out, fmt.Errorf("OOSEnd %s must be after ISOOSplit %s", cfg.OOSEnd, cfg.ISOOSplit)
	}
	totalDays := int(oosEnd.Sub(isStart).Hours() / 24)
	isDays := int(split.Sub(isStart).Hours() / 24)

	// Build the train/test funcs that bridge indices → date strings
	// → BacktestRunner calls. search.WalkForwardValidator expects
	// Metrics-only callbacks (no error), so per-window failures are
	// captured in runErr and surfaced to the caller after Validate
	// returns. Returning zero Metrics on a failed window is benign:
	// the validator will still aggregate it, but we'll check runErr
	// and discard the result.
	stockPool := cfg.StockPool
	dateAt := func(idx int) string {
		return isStart.AddDate(0, 0, idx).Format("2006-01-02")
	}
	var runErr error
	runBacktestOnce := func(startIdx, endIdx int) search.Metrics {
		if runErr != nil {
			return search.Metrics{}
		}
		startDate := dateAt(startIdx)
		endDate := dateAt(endIdx)
		bm, e := lockedRunner.RunBacktestWithLockedParams(ctx, formula, stockPool, startDate, endDate, *locked)
		if e != nil {
			runErr = fmt.Errorf("backtest %s..%s failed: %w", startDate, endDate, e)
			return search.Metrics{}
		}
		return search.Metrics{TotalReturn: bm.Return, SharpeRatio: bm.Sharpe}
	}
	// isDays is informational (single-window path uses validator
	// defaults; kept for clarity / future overrides).
	_ = isDays

	wfv := a.walkForward
	if wfv == nil {
		wfv = search.NewWalkForwardValidator()
	}
	wfv = wfv.WithSizes(cfg.MinTrainDays, cfg.MinTestDays)

	// Dispatch: multi-window (step-forward) vs single split. Both
	// paths share the runBacktestOnce closure so the error sentinel
	// is uniform.
	var wfResult *search.WalkForwardResult
	if cfg.StepSizeDays > 0 {
		wfResult, err = wfv.ValidateMultipleWindows(totalDays, cfg.StepSizeDays, runBacktestOnce, runBacktestOnce)
	} else {
		wfResult, err = wfv.Validate(totalDays, runBacktestOnce, runBacktestOnce)
	}
	if err != nil {
		return out, err
	}
	if runErr != nil {
		// One of the per-window backtests failed.
		return out, runErr
	}

	isSharpe := wfResult.ISMetrics.SharpeRatio
	oosSharpe := wfResult.OOSMetrics.SharpeRatio

	// Gap = max(0, (IS - OOS)) / max(|IS|, epsilon).
	//
	// Rationale per quadrant:
	//   - IS > 0, OOS < IS: degradation → gap = (IS-OOS)/IS > 0
	//   - IS > 0, OOS >= IS: improvement → gap = 0
	//   - IS < 0, OOS > IS: improvement → gap = 0
	//   - IS < 0, OOS <= IS: further degradation → gap = (IS-OOS)/|IS| > 0
	//   - IS = 0: degenerate, gap = 0 (no in-sample signal to lose)
	//
	// Clamping the numerator at 0 means "OOS beats IS" is never
	// treated as a degradation, even when IS is negative.
	denom := math.Abs(isSharpe)
	if denom < 1e-9 {
		denom = 1e-9
	}
	numerator := isSharpe - oosSharpe
	if numerator < 0 {
		numerator = 0
	}
	gap := numerator / denom
	return L4WalkForwardOutcome{
		ISSharpe:    isSharpe,
		OOSSharpe:   oosSharpe,
		SharpeGap:   gap,
		Robustness:  wfResult.Robustness,
		OverfitRisk: wfResult.OverfitRisk,
		Windows:     wfResult.Windows,
		Limit:       cfg.SharpeGapLimit,
	}, nil
}

// L4WalkForwardOutcome is the structured result of runWalkForward.
// ValidationResult embeds the Sharpe / Risk / Gap fields and
// downstream consumers can read Windows for per-window breakdown.
type L4WalkForwardOutcome struct {
	ISSharpe    float64
	OOSSharpe   float64
	SharpeGap   float64
	Robustness  float64
	OverfitRisk string
	Windows     []search.WindowResult
	Limit       float64
}
