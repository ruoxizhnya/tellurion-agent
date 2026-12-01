package builtin

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"tellurion-agent/pkg/ai/tools"
	"tellurion-agent/pkg/aistore"
)

// ─── WalkForwardRunner (narrow interface) ─────────────────────────────
//
// WalkForwardRunner is the narrow interface WalkForwardValidateTool
// depends on. The concrete *pkg/backtest/walkforward.WalkForwardEngine
// satisfies it via an adapter in cmd/analysis/setup.go (composition root).
//
// We define the interface here (rather than in pkg/backtest/contracts) because
// it takes domain.WalkForwardParams which would force contracts to
// import more types. Keeping it local to builtin is the pragmatic
// choice — the only consumer is this Tool, and the only implementor
// is the adapter in setup.go.
//
// If a second consumer appears later (e.g. an AI agent), the interface
// can be promoted to pkg/backtest/contracts.
type WalkForwardRunner interface {
	// RunWalkForward runs walk-forward validation for a named strategy
	// over the given stock pool and date range, using train_days/test_days
	// window sizes and the caller-supplied purge/embargo band. Returns the
	// report plus core's leakage-control attestation; the Tool compresses
	// it into a summary for the agent.
	RunWalkForward(
		ctx context.Context,
		strategyName string,
		stockPool []string,
		startDate, endDate string,
		params domain.WalkForwardParams,
		band PurgeEmbargo,
	) (*WalkForwardOutcome, error)
}

// PurgeEmbargo 是训练段与测试段之间的泄漏隔离带（交易日粒度）：
// PurgeDays 从训练段尾部切除，EmbargoDays 让测试段再往后空出。
//
// 这是 core V-27 起的必填输入，**本仓不代填默认值** —— 默认值无法自证「窗口
// 在看结果之前就定死」，也不知道策略的标签跨度。缺参就在这里报错。
type PurgeEmbargo struct {
	PurgeDays   int
	EmbargoDays int
}

// Gap 返回训练段与测试段之间应空出的交易日总数。
func (p PurgeEmbargo) Gap() int { return p.PurgeDays + p.EmbargoDays }

// OOSStatus 取值（对齐 core `LeakageControl.oos_status`）。拒绝态（缺隔离带 /
// 改参 / 带客户端锁）是 400 且不产出报告，不落在这个枚举里。
const (
	OOSStatusLocked   = "locked"
	OOSStatusUnlocked = "unlocked"
)

// PurgeEmbargoAttestation 是本次运行**真正生效**的隔离带及其来源。
type PurgeEmbargoAttestation struct {
	PurgeDays   int
	EmbargoDays int
	GapDays     int
	Source      string
}

// TestWindowLockAttestation 是测试窗锁的状态（谁签发、几折、何时）。
type TestWindowLockAttestation struct {
	Locked   bool
	Digest   string
	Folds    int
	Issuer   string
	IssuedAt string
}

// LeakageControl 是 core 并入报告的 `leakage_control` 自证块（V-27）。
//
// 它回答「这份报告的样本外结论立不立得住」：OOSValid 且 OOSStatus=locked 才算
// 样本外证据。没有这个块 / 块里说未锁定时，工具层不得声称「样本外通过」。
type LeakageControl struct {
	PurgeEmbargo   PurgeEmbargoAttestation
	TestWindowLock TestWindowLockAttestation
	OOSValid       bool
	OOSStatus      string
	Warnings       []string
}

// WalkForwardOutcome 是 runner 的一次成功结果：报告 + 自证块。
//
// LeakageControl 为 nil 表示响应里没有自证块（旧 core 或非该端点产出）——
// 那不是「默认有效」，按未锁定处理。
type WalkForwardOutcome struct {
	Report         *domain.WalkForwardReport
	LeakageControl *LeakageControl
}

// ─── WalkForwardValidateTool ───────────────────────────────────────────
//
// L4 validation gate: runs walk-forward validation to detect overfitting.
// Splits the date range into train/test windows, runs backtest on each,
// and measures OOS (out-of-sample) performance degradation vs IS
// (in-sample). Returns a structured summary focused on what the agent
// needs to decide: is this strategy robust, or does it overfit?
//
// L4 GateDecision (embedded in the summary):
//   - level    = "L4"
//   - passed   = (gap <= GateL4MaxSharpeGap) AND (oosSharpe >= GateL4MinOOSSharpe)
//   - reason   = "passed" | "sharpe_gap_exceeded" | "low_oos_sharpe"
//   - recommendation = LLM-facing actionable hint (Chinese)
//
// Where gap = 1 - AvgDegradation (AvgDegradation is the OOS/IS Sharpe
// RATIO from the engine). gap = 0 means OOS == IS (no overfit); gap = 1
// means OOS = 0 (total overfit). Note: the L4 gate thresholds differ
// from the engine's internal OverallPass (which uses AvgTestSharpe > 0.5
// AND AvgDegradation < 0.7). The L4 `passed` field may therefore differ
// from `overall_pass` — that's intentional; the gate is the canonical
// decision point for "should Hermes save this strategy to the gene pool?".
//
// Tool name: "walk_forward_validate"
// Input: strategy_name, stock_pool, start_date, end_date (required);
//
//	train_days (default 250), test_days (default 60);
//	purge_days, embargo_days (required, **no default** — core rejects a
//	walk-forward run without a leakage band)
//
// Output: *walkForwardSummary (LLM-friendly compressed report + GateDecision
// + the leakage-control attestation)
//
// Leakage-control semantics (V-27): the response carries `leakage_control`.
// Only `oos_valid=true` AND `oos_status=locked` reports may be read as
// out-of-sample evidence. When it is false (or the block is missing), the L4
// gate is forced to fail with reason `oos_not_locked` and `oos_conclusion`
// says "未锁定/不作为样本外证据" with the cause — the tool must never report
// "样本外通过" off an unlocked run.
//
// Design deviation (hermes-agent-integration-system-design.md §3.2):
// the design doc specifies a `strategy_yaml` parameter so Hermes can
// validate an ad-hoc YAML strategy without registering it. That path
// requires a "register temp strategy from YAML" capability which is
// Phase 2. For Phase 1 we accept a `strategy_name` (already-registered)
// + explicit `stock_pool`, matching the existing WalkForwardEngine API.
type WalkForwardValidateTool struct {
	runner WalkForwardRunner
	// recorder 是实验日志落点（nil = 只跑不记账）。走查同样是一次实验，
	// 接上后每次调用都写一行 ai.experiments。
	recorder ExperimentRecorder
}

var _ tools.Tool = (*WalkForwardValidateTool)(nil)

var _ tools.NetworkDeclarer = (*WalkForwardValidateTool)(nil)

// DeclareNetwork 声明本工具的出网目标：walk-forward runner 背后的 core。
func (t *WalkForwardValidateTool) DeclareNetwork() []tools.NetworkTarget {
	return networkTargetsOf(t.runner)
}

// NewWalkForwardValidateTool constructs a WalkForwardValidateTool backed
// by runner. Panics if runner is nil — wiring bug, fail loud at startup.
func NewWalkForwardValidateTool(runner WalkForwardRunner) *WalkForwardValidateTool {
	if runner == nil {
		panic("builtin: NewWalkForwardValidateTool called with nil WalkForwardRunner")
	}
	return &WalkForwardValidateTool{runner: runner}
}

func (t *WalkForwardValidateTool) Name() string { return "walk_forward_validate" }

// WithExperimentRecorder 接上实验日志落点（nil 合法，等价于不记账）。
func (t *WalkForwardValidateTool) WithExperimentRecorder(rec ExperimentRecorder) *WalkForwardValidateTool {
	t.recorder = rec
	return t
}

func (t *WalkForwardValidateTool) Description() string {
	return "Run walk-forward validation to detect overfitting (L4 gate). Splits the date range into train/test windows, runs backtest on each, and measures out-of-sample performance degradation. Returns avg OOS Sharpe, degradation ratio, overfit score, and per-window breakdown. Slow (~minutes) — only call after L1-L3 gates pass."
}

func (t *WalkForwardValidateTool) Parameters() []tools.Parameter {
	return []tools.Parameter{
		{
			Name:        "strategy_name",
			Type:        "string",
			Description: "Name of a previously-registered strategy to validate.",
			Required:    true,
		},
		{
			Name:        "stock_pool",
			Type:        "[]string",
			Description: "Stock symbols to validate over, e.g. [\"000001.SZ\", \"600000.SH\"].",
			Required:    true,
		},
		{
			Name:        "start_date",
			Type:        "string",
			Description: "Validation window start date in YYYY-MM-DD format. Should span at least train_days+test_days of trading days.",
			Required:    true,
		},
		{
			Name:        "end_date",
			Type:        "string",
			Description: "Validation window end date in YYYY-MM-DD format.",
			Required:    true,
		},
		{
			Name:        "train_days",
			Type:        "int",
			Description: "Training window size in trading days (~250 = 1 year).",
			Required:    false,
			Default:     250,
		},
		{
			Name:        "test_days",
			Type:        "int",
			Description: "Test window size in trading days (~60 = 3 months). Also used as step size for rolling windows.",
			Required:    false,
			Default:     60,
		},
		{
			Name:        "purge_days",
			Type:        "int",
			Description: "Trading days cut from the tail of each training window (half of the leakage band). REQUIRED with no default: core rejects a walk-forward run that omits the band or sets both days to 0 (400, no report). Pick a value >= the strategy's label horizon.",
			Required:    true,
		},
		{
			Name:        "embargo_days",
			Type:        "int",
			Description: "Extra trading days left empty between training end and test start. REQUIRED with no default; purge_days + embargo_days must be >= 1. Without a band the report cannot be used as out-of-sample evidence.",
			Required:    true,
		},
	}
}

func (t *WalkForwardValidateTool) OutputSchema() tools.OutputSchema {
	return tools.OutputSchema{
		Type:        "object",
		Description: "Walk-forward validation summary + L4 GateDecision + leakage-control attestation. Focus on avg_test_sharpe (OOS performance), avg_degradation (OOS/IS ratio, <0.5 = high overfit), overall_pass (engine's pass), the L4 gate fields (level/passed/reason/recommendation), and oos_conclusion — when leakage_control.oos_valid is false the run is NOT out-of-sample evidence.",
		Fields: []tools.OutputField{
			{Name: "strategy_id", Type: "string", Description: "Strategy name validated."},
			{Name: "num_windows", Type: "int", Description: "Number of walk-forward windows tested."},
			{Name: "avg_test_sharpe", Type: "float", Description: "Average out-of-sample Sharpe ratio. >0.5 is acceptable; >1.0 is strong."},
			{Name: "avg_degradation", Type: "float", Description: "OOS Sharpe / IS Sharpe. >0.7 = low overfit; 0.5-0.7 = medium; <0.5 = high overfit."},
			{Name: "overfit_score", Type: "float", Description: "0-1, higher = more overfit. Derived from degradation + variance."},
			{Name: "overall_pass", Type: "bool", Description: "Engine's internal pass flag (AvgTestSharpe > 0.5 AND AvgDegradation < 0.7). Informational: an unlocked run must not be read as an OOS pass."},
			{Name: "pass_rate", Type: "float", Description: "Fraction of windows that passed (0..1)."},
			{Name: "windows", Type: "array", Description: "Per-window breakdown: train_sharpe, test_sharpe, test_return, test_max_drawdown."},
			{Name: "leakage_control", Type: "object", Description: "core's attestation block: purge_embargo (effective purge_days/embargo_days/gap_days/source), test_window_lock (locked/digest/folds/issuer/issued_at), oos_valid, oos_status (locked|unlocked), warnings."},
			{Name: "oos_conclusion", Type: "string", Description: "Explicit verdict (Chinese). \"未锁定/不作为样本外证据：<reason>\" when oos_valid=false; otherwise states OOS pass/fail under the locked band."},
			{Name: "level", Type: "string", Description: "Gate identifier: always \"L4\"."},
			{Name: "passed", Type: "bool", Description: "true only if the leakage control is sealed (oos_valid=true AND oos_status=locked) AND the L4 thresholds hold (gap <= 0.30 AND avg_test_sharpe >= 0.30)."},
			{Name: "reason", Type: "string", Description: "Machine-readable reason code: \"passed\", \"sharpe_gap_exceeded\", \"low_oos_sharpe\", or \"oos_not_locked\" (run not usable as OOS evidence)."},
			{Name: "recommendation", Type: "string", Description: "LLM-facing actionable hint (Chinese)."},
		},
	}
}

func (t *WalkForwardValidateTool) Execute(ctx context.Context, args map[string]interface{}) (interface{}, error) {
	strategyName, err := requireString(args, "strategy_name")
	if err != nil {
		return nil, err
	}
	stockPool, err := requireStringSlice(args, "stock_pool")
	if err != nil {
		return nil, err
	}
	startDate, err := requireString(args, "start_date")
	if err != nil {
		return nil, err
	}
	endDate, err := requireString(args, "end_date")
	if err != nil {
		return nil, err
	}
	// 窗口参数三态（contracts AD-5）：没给 ⇒ nil，由 core 按默认 250/60 跑；
	// 显式给了就必须为正 —— **不把 nil 代填成默认值，也不把显式 0 折成默认**。
	trainDays, err := optionalIntPtr(args, "train_days")
	if err != nil {
		return nil, err
	}
	testDays, err := optionalIntPtr(args, "test_days")
	if err != nil {
		return nil, err
	}
	// 隔离带**必须**由调用方显式给出：core 会拒绝缺省/合计为 0 的请求（400），
	// 本层不代填默认值 —— 代填出来的 gap 无法自证「看结果之前就定死」。
	purgeDays, err := requireInt(args, "purge_days")
	if err != nil {
		return nil, fmt.Errorf("%w；隔离带必须显式给出（purge_days + embargo_days >= 1，没有默认值）", err)
	}
	embargoDays, err := requireInt(args, "embargo_days")
	if err != nil {
		return nil, fmt.Errorf("%w；隔离带必须显式给出（purge_days + embargo_days >= 1，没有默认值）", err)
	}

	if trainDays != nil && *trainDays <= 0 {
		return nil, fmt.Errorf("%w: train_days must be positive, got %d", tools.ErrInvalidArgs, *trainDays)
	}
	if testDays != nil && *testDays <= 0 {
		return nil, fmt.Errorf("%w: test_days must be positive, got %d", tools.ErrInvalidArgs, *testDays)
	}
	if purgeDays < 0 {
		return nil, fmt.Errorf("%w: purge_days must not be negative, got %d", tools.ErrInvalidArgs, purgeDays)
	}
	if embargoDays < 0 {
		return nil, fmt.Errorf("%w: embargo_days must not be negative, got %d", tools.ErrInvalidArgs, embargoDays)
	}

	band := PurgeEmbargo{PurgeDays: purgeDays, EmbargoDays: embargoDays}
	if band.Gap() == 0 {
		return nil, fmt.Errorf("%w: purge_days and embargo_days are both 0 — a walk-forward run without a leakage band cannot be used as out-of-sample evidence; set at least one of them to >= 1", tools.ErrInvalidArgs)
	}

	params := domain.WalkForwardParams{
		TrainDays: trainDays,
		TestDays:  testDays,
	}
	// 窗口不重叠是本工具的口径：给了 test_days 就把 step_days 钉成同值；
	// 没给 test_days 时 step 也不给（core 的默认 60 与 test 默认 60 同值）。
	if testDays != nil {
		step := *testDays
		params.StepDays = &step
	}

	// 与 backtest.run 同一口径：真跑之前先落一行，失败也要收尾成 failed。
	expID := startToolExperiment(ctx, t.recorder, t.Name(), strategyName, map[string]any{
		"strategy_name": strategyName,
		"stock_pool":    stockPool,
		"start_date":    startDate,
		"end_date":      endDate,
		"train_days":    trainDays,
		"test_days":     testDays,
		"purge_days":    purgeDays,
		"embargo_days":  embargoDays,
	})

	outcome, err := t.runner.RunWalkForward(ctx, strategyName, stockPool, startDate, endDate, params, band)
	if err != nil {
		finishToolExperiment(ctx, t.recorder, expID, nil, err.Error())
		return nil, fmt.Errorf("walk_forward_validate: %w", err)
	}
	if outcome == nil || outcome.Report == nil {
		finishToolExperiment(ctx, t.recorder, expID, nil, "runner returned no report")
		return nil, fmt.Errorf("walk_forward_validate: runner returned no report")
	}

	summary := summarizeWalkForwardReport(outcome.Report, outcome.LeakageControl)
	var metrics *aistore.ExperimentMetrics
	if summary != nil {
		metrics = &aistore.ExperimentMetrics{
			SharpeRatio: summary.AvgTestSharpe,
			TotalReturn: summary.AvgTestReturn,
		}
	}
	finishToolExperiment(ctx, t.recorder, expID, metrics, "")
	return summary, nil
}

// ─── summary types ─────────────────────────────────────────────────────

// walkForwardSummary is the LLM-friendly compressed view of a
// domain.WalkForwardReport. The full report embeds *domain.BacktestResult
// per window (with portfolio_values arrays, trade lists, etc.) which is
// far more than an agent needs to decide "overfit or not". This summary
// keeps only the decision-relevant scalars + a thin per-window breakdown
// + the L4 GateDecision (embedded).
type walkForwardSummary struct {
	StrategyID     string          `json:"strategy_id"`
	NumWindows     int             `json:"num_windows"`
	AvgTestSharpe  float64         `json:"avg_test_sharpe"`
	AvgTestReturn  float64         `json:"avg_test_return"`
	AvgDegradation float64         `json:"avg_degradation"`
	OverfitScore   float64         `json:"overfit_score"`
	OverallPass    bool            `json:"overall_pass"`
	PassRate       float64         `json:"pass_rate"`
	Windows        []windowSummary `json:"windows"`

	// UndefinedMetrics 是 core 显式标成「未定义」（导出为 null）的报告级指标及原因。
	// 有了它，0 就不再需要被猜成「未定义」还是「真是 0」。
	UndefinedMetrics []domain.UndefinedMetric `json:"undefined_metrics,omitempty"`

	// LeakageControl 是 core 的泄漏控制自证块（nil = 响应里没有这个块）。
	// oos_valid=false 时下面的 GateDecision 一定是未通过。
	LeakageControl *leakageControlSummary `json:"leakage_control"`

	// OOSConclusion 是给 LLM 的一句话结论。oos_valid=false 时它明确写成
	// 「未锁定/不作为样本外证据：<原因>」，避免把窗口指标读成「样本外通过」。
	OOSConclusion string `json:"oos_conclusion"`

	// GateDecision is the L4 gate result. Pass requires BOTH:
	//   - leakage control sealed: oos_valid=true AND oos_status=locked
	//   - gap <= GateL4MaxSharpeGap AND AvgTestSharpe >= GateL4MinOOSSharpe
	// where gap = 1 - AvgDegradation. May differ from OverallPass (which
	// uses the engine's internal thresholds).
	GateDecision
}

// leakageControlSummary 是自证块的可读镜像。
type leakageControlSummary struct {
	PurgeEmbargo   purgeEmbargoSummary   `json:"purge_embargo"`
	TestWindowLock testWindowLockSummary `json:"test_window_lock"`
	OOSValid       bool                  `json:"oos_valid"`
	OOSStatus      string                `json:"oos_status"`
	Warnings       []string              `json:"warnings,omitempty"`
}

type purgeEmbargoSummary struct {
	PurgeDays   int    `json:"purge_days"`
	EmbargoDays int    `json:"embargo_days"`
	GapDays     int    `json:"gap_days"`
	Source      string `json:"source"`
}

type testWindowLockSummary struct {
	Locked   bool   `json:"locked"`
	Digest   string `json:"digest,omitempty"`
	Folds    int    `json:"folds,omitempty"`
	Issuer   string `json:"issuer,omitempty"`
	IssuedAt string `json:"issued_at,omitempty"`
}

type windowSummary struct {
	WindowIndex int     `json:"window_index"`
	TrainStart  string  `json:"train_start"`
	TrainEnd    string  `json:"train_end"`
	TestStart   string  `json:"test_start"`
	TestEnd     string  `json:"test_end"`
	TrainSharpe float64 `json:"train_sharpe"`
	TestSharpe  float64 `json:"test_sharpe"`
	TestReturn  float64 `json:"test_return"`
	TestMaxDD   float64 `json:"test_max_drawdown"`
	OOSvsTrain  float64 `json:"oos_vs_train"`

	// UndefinedMetrics 同报告级口径，逐窗口带自己的未定义清单。
	UndefinedMetrics []domain.UndefinedMetric `json:"undefined_metrics,omitempty"`
}

// summarizeWalkForwardReport compresses a full WalkForwardReport into
// the summary struct and computes the L4 GateDecision. Returns nil for
// nil input (defensive).
//
// control 是 core 的泄漏控制自证块；nil 表示响应里没有这个块，按未锁定处理
// （不能默认「旧 core 就是有效的」）。
func summarizeWalkForwardReport(r *domain.WalkForwardReport, control *LeakageControl) *walkForwardSummary {
	if r == nil {
		return nil
	}

	windows := make([]windowSummary, 0, len(r.Windows))
	for _, w := range r.Windows {
		if w == nil {
			continue
		}
		windows = append(windows, windowSummary{
			WindowIndex: w.WindowIndex,
			TrainStart:  w.TrainStart,
			TrainEnd:    w.TrainEnd,
			TestStart:   w.TestStart,
			TestEnd:     w.TestEnd,
			TrainSharpe: w.TrainSharpe,
			TestSharpe:  w.TestSharpe,
			TestReturn:  w.TestReturn,
			TestMaxDD:   w.TestMaxDrawdown,
			OOSvsTrain:  w.OOSvsTrain,

			UndefinedMetrics: w.UndefinedMetrics,
		})
	}

	// L4 gate: convert AvgDegradation (OOS/IS ratio) to gap (1 - ratio).
	// gap = 0 → no overfit; gap = 1 → total overfit.
	//
	// 未定义态（2026-12-01 裁决）：core 现在把 NaN 导出成 null，并在对象上附
	// undefined_metrics。null 解回 float64 会落 0，直接用 0 算 gap 等于把「未定义」
	// 伪造成「零衰减 = 最好」——所以这里先查显式清单，命中即按最保守的 gap=1.0
	// （判不通过），且把原因带进 GateDecision。
	var gap float64
	avgDegradedUndefined := hasUndefinedMetric(r.UndefinedMetrics, "avg_degradation")
	// NaN 只在进程内直连引擎时还可能出现（走 HTTP 时 core 已把它导成 null），保留旧口径。
	if avgDegradedUndefined || math.IsNaN(r.AvgDegradation) {
		gap = 1.0
	} else {
		gap = 1.0 - r.AvgDegradation
	}
	oosSharpe := r.AvgTestSharpe
	oosUndefined := hasUndefinedMetric(r.UndefinedMetrics, "avg_test_sharpe")
	thresholdPassed := !avgDegradedUndefined && !oosUndefined &&
		gap <= GateL4MaxSharpeGap && oosSharpe >= GateL4MinOOSSharpe

	reason := gateReasonL4(thresholdPassed, gap, oosSharpe)
	if avgDegradedUndefined || oosUndefined {
		reason = "not enough defined metrics to judge: " + undefinedReason(r.UndefinedMetrics, "avg_degradation", "avg_test_sharpe")
	}

	// 泄漏控制优先：没有锁定的报告，阈值再漂亮也不能读成「样本外通过」。
	// 未锁定态的原因单独带出来，让 LLM 知道要补什么（隔离带 / 测试窗锁）。
	leakSummary, unlockedReason := summarizeLeakageControl(control)
	sealed := unlockedReason == ""

	passed := sealed && thresholdPassed
	recommendation := gateRecommendationL4(thresholdPassed, gap, oosSharpe)
	conclusion := oosPassConclusion(passed, leakSummary, reason, gap)
	if !sealed {
		reason = GateReasonOOSNotLocked
		recommendation = "本报告未锁定，不得作为样本外证据：" + unlockedReason +
			"。窗口指标只能当稳健性参考，不能作为「样本外通过」的依据；请给出隔离带（purge_days / embargo_days）并让 core 签发测试窗锁后重跑。"
		conclusion = "未锁定/不作为样本外证据：" + unlockedReason
	}

	return &walkForwardSummary{
		StrategyID:       r.StrategyID,
		NumWindows:       len(r.Windows),
		AvgTestSharpe:    r.AvgTestSharpe,
		AvgTestReturn:    r.AvgTestReturn,
		AvgDegradation:   r.AvgDegradation,
		OverfitScore:     r.OverfitScore,
		OverallPass:      r.OverallPass,
		PassRate:         r.PassRate,
		Windows:          windows,
		UndefinedMetrics: r.UndefinedMetrics,
		LeakageControl:   leakSummary,
		OOSConclusion:    conclusion,
		GateDecision: GateDecision{
			Level:          "L4",
			Passed:         passed,
			Reason:         reason,
			Recommendation: recommendation,
		},
	}
}

// summarizeLeakageControl 把自证块压成可读镜像，并返回「为什么不能当样本外证据」。
// 第二个返回值为空串表示已锁定（oos_valid=true 且 oos_status=locked 且 gap>=1）。
func summarizeLeakageControl(c *LeakageControl) (*leakageControlSummary, string) {
	if c == nil {
		return nil, "响应未带 leakage_control 自证块（无法自证隔离带与测试窗锁）"
	}
	summary := &leakageControlSummary{
		PurgeEmbargo: purgeEmbargoSummary{
			PurgeDays:   c.PurgeEmbargo.PurgeDays,
			EmbargoDays: c.PurgeEmbargo.EmbargoDays,
			GapDays:     c.PurgeEmbargo.GapDays,
			Source:      c.PurgeEmbargo.Source,
		},
		TestWindowLock: testWindowLockSummary{
			Locked:   c.TestWindowLock.Locked,
			Digest:   c.TestWindowLock.Digest,
			Folds:    c.TestWindowLock.Folds,
			Issuer:   c.TestWindowLock.Issuer,
			IssuedAt: c.TestWindowLock.IssuedAt,
		},
		OOSValid:  c.OOSValid,
		OOSStatus: c.OOSStatus,
		Warnings:  c.Warnings,
	}
	if !c.OOSValid {
		msg := "core 标记 oos_valid=false"
		if len(c.Warnings) > 0 {
			msg += "：" + strings.Join(c.Warnings, "；")
		}
		return summary, msg
	}
	if c.OOSStatus != OOSStatusLocked {
		return summary, "oos_status=" + quoteOrEmpty(c.OOSStatus) + "（测试窗未锁定）"
	}
	if c.PurgeEmbargo.GapDays < 1 {
		return summary, "隔离带 gap_days=" + strconv.Itoa(c.PurgeEmbargo.GapDays) + "（<1，训练与测试之间没有空出交易日）"
	}
	return summary, ""
}

// oosPassConclusion 生成锁定态下的一句话结论。
func oosPassConclusion(passed bool, leak *leakageControlSummary, reason string, gap float64) string {
	if passed {
		if leak != nil {
			return "样本外通过（已锁定，隔离带 gap_days=" + strconv.Itoa(leak.PurgeEmbargo.GapDays) + "）"
		}
		return "样本外通过（已锁定）"
	}
	switch reason {
	case GateReasonSharpeGapExceeded:
		return "样本外未通过（已锁定）：IS/OOS Sharpe 差距超阈值（gap=" + strconv.FormatFloat(gap, 'f', 2, 64) + "）"
	case GateReasonLowOOSSharpe:
		return "样本外未通过（已锁定）：OOS Sharpe 低于阈值"
	default:
		return "样本外未通过（已锁定）：" + reason
	}
}

// quoteOrEmpty 让空状态在结论里也是显式的（而不是一段空白）。
func quoteOrEmpty(s string) string {
	if s == "" {
		return `""`
	}
	return strconv.Quote(s)
}

// hasUndefinedMetric 判断某个指标是否被 core 显式标成未定义。
func hasUndefinedMetric(list []domain.UndefinedMetric, metric string) bool {
	for _, m := range list {
		if m.Metric == metric {
			return true
		}
	}
	return false
}

// undefinedReason 汇总指定指标中**确实**未定义的那几个的说明，供 GateDecision 的可读理由用。
func undefinedReason(list []domain.UndefinedMetric, metrics ...string) string {
	parts := make([]string, 0, len(metrics))
	for _, want := range metrics {
		for _, m := range list {
			if m.Metric == want {
				parts = append(parts, m.Metric+" ("+m.Reason+")")
			}
		}
	}
	if len(parts) == 0 {
		return "metrics undefined"
	}
	return strings.Join(parts, "; ")
}
