package agents

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/ruoxizhnya/tellurion-kit/statistics"
	"tellurion-agent/pkg/ai/client"
	"tellurion-agent/pkg/ai/gene_pool"
	"tellurion-agent/pkg/ai/metrics"
	"tellurion-agent/pkg/ai/search"
	"tellurion-agent/pkg/ai/validator"
)

// ExpressionValidator 是表达式静态校验的最小面（`*client.ExpressionClient`
// 满足）。QT-17 S3-c-4：DSL 的 Parse + 闸门只在 core 一处实现，本包不再
// import `tellurion/pkg/expression`。
type ExpressionValidator interface {
	Validate(ctx context.Context, expression string) (*client.ExpressionValidation, error)
}

// FactorSampler 是「按符号区间取因子值」的最小面（`*client.FactorClient`
// 满足）。L2 的 NaN / 方差检查需要真实值，取数在 core 进程内完成。
type FactorSampler interface {
	ComputeFactor(ctx context.Context, req client.ComputeFactorRequest) (map[string][]float64, error)
}

// ValidationLevel defines the depth of validation.
type ValidationLevel int

const (
	// L1Syntax validates formula syntax only.
	L1Syntax ValidationLevel = 1
	// L2QuickEval validates with quick evaluation on sample data.
	L2QuickEval ValidationLevel = 2
	// L3StandardBacktest runs full backtest.
	L3StandardBacktest ValidationLevel = 3
	// L4WalkForward runs walk-forward validation.
	L4WalkForward ValidationLevel = 4
)

// ValidationResult holds the result of factor validation.
type ValidationResult struct {
	Level       ValidationLevel `json:"level"`
	Passed      bool            `json:"passed"`
	Score       float64         `json:"score"`
	IC          float64         `json:"ic"`
	IR          float64         `json:"ir"`
	Turnover    float64         `json:"turnover"`
	Sharpe      float64         `json:"sharpe"`
	Errors      []string        `json:"errors,omitempty"`
	Warnings    []string        `json:"warnings,omitempty"`
	Formula     string          `json:"formula"`
	Inputs      []string        `json:"inputs"`
	Description string          `json:"description"`

	// P1-12 L4 walk-forward fields. Populated only when level >= L4
	// and a BacktestRunner is configured. Empty otherwise.
	ISSharpe    float64 `json:"is_sharpe,omitempty"`
	OOSSharpe   float64 `json:"oos_sharpe,omitempty"`
	SharpeGap   float64 `json:"sharpe_gap,omitempty"`
	Robustness  float64 `json:"robustness,omitempty"`
	OverfitRisk string  `json:"overfit_risk,omitempty"`
	WindowCount int     `json:"window_count,omitempty"`

	// V-40.P2 校验腿：回测锁定口径的判定。
	//
	// LockStatus 三值：
	//   - LockStatusLocked：声明齐全，请求真的带上了 locked_params；
	//   - LockStatusUnverifiable：声明缺失/不合规（或 core 拒了这份锁）——
	//     **没有发请求**，结论进 LockIssues + Errors，不是工具错误；
	//   - LockStatusDrift：core 报声明值与实际生效值不一致，不可重试。
	//
	// 空串表示本次校验没有走到需要回测的层级。LockedParams 是实际下发的锁
	// （取值逐项来自被校验对象的声明），供报告与复现使用。
	LockStatus   string               `json:"lock_status,omitempty"`
	LockedParams *client.LockedParams `json:"locked_params,omitempty"`
	LockIssues   []string             `json:"lock_issues,omitempty"`

	// lockedDeclaration 是「被校验对象的声明」本身（策略产物 /
	// skill.SkillSpec.LockedParams）。不导出、不上 wire：它是本次校验的输入，
	// 结论落在 LockStatus / LockIssues / LockedParams 上。
	lockedDeclaration map[string]interface{}
}

// ValidateAgent validates factor hypotheses through multiple levels.
type ValidateAgent struct {
	icCalc        *metrics.ICCalculator
	turnoverCalc  *metrics.TurnoverCalculator
	validator     ExpressionValidator
	factorSampler FactorSampler
	btClient      *client.BacktestClient
	codeValidator *validator.CodeValidator

	// defaultStockPool is the universe used by validateL3 when running
	// a quick backtest. S7-P0-3 (ODR-043-3): previously hardcoded to
	// US tickers (see ODR-043-3 for the exact symbols) which cannot
	// resolve in the A-share backtest engine. Now defaults to a small
	// set of liquid A-share large-caps and can be overridden via
	// SetStockPool.
	defaultStockPool []string

	// P1-12 (ODR-013 Sprint 6): L4 walk-forward dependencies.
	// btRunner is the pluggable backtest surface. nil disables L4
	// (validateL4 falls back to the legacy "requires walk-forward
	// integration" warning). Set via SetBacktestRunner.
	btRunner BacktestRunner
	// walkForward is the underlying search.WalkForwardValidator.
	// nil → runWalkForward uses a fresh default (no shared state).
	walkForward *search.WalkForwardValidator
	// l4Cfg is the active L4 window / gap config. nil → package
	// defaults from validate_l4.go. Set via SetL4Config.
	l4Cfg *L4Config
}

// defaultAShareStockPool is the default L3 validation universe: a small
// set of liquid A-share large-caps spanning banking, real estate, and
// consumer sectors. These symbols resolve in the project's A-share
// backtest engine (PostgreSQL stocks table) and give a quick but
// meaningful Sharpe signal during factor validation.
//
// S7-P0-3 (ODR-043-3): replaces the prior US-ticker default (see
// ODR-043-3 for the exact symbols) which produced misleading L3
// failures because those symbols do not exist in the A-share data store.
var defaultAShareStockPool = []string{
	"000001.SZ", // 平安银行 (Ping An Bank)
	"000002.SZ", // 万科A (Vanke)
	"600000.SH", // 浦发银行 (SPDB)
	"600519.SH", // 贵州茅台 (Kweichow Moutai)
}

// NewValidateAgent creates a new ValidateAgent.
//
// validator 是必需的 L1 依赖（core 的表达式校验端点）；nil 时 L1 会
// fail-closed 报「未配置校验器」，而不是本地猜一个结论。
func NewValidateAgent(exprValidator ExpressionValidator) *ValidateAgent {
	return &ValidateAgent{
		icCalc:           metrics.NewICCalculator(),
		turnoverCalc:     metrics.NewTurnoverCalculator(),
		validator:        exprValidator,
		codeValidator:    validator.NewCodeValidator(),
		defaultStockPool: append([]string(nil), defaultAShareStockPool...),
	}
}

// NewValidateAgentWithBacktest creates a ValidateAgent with backtest client.
// P1-12: also auto-wires a BacktestRunner from the client so L4 walk-forward
// works out of the box when the backtest service is reachable.
func NewValidateAgentWithBacktest(exprValidator ExpressionValidator, btClient *client.BacktestClient) *ValidateAgent {
	a := &ValidateAgent{
		icCalc:           metrics.NewICCalculator(),
		turnoverCalc:     metrics.NewTurnoverCalculator(),
		validator:        exprValidator,
		btClient:         btClient,
		codeValidator:    validator.NewCodeValidator(),
		btRunner:         NewHTTPBacktestRunner(btClient),
		walkForward:      search.NewWalkForwardValidator(),
		defaultStockPool: append([]string(nil), defaultAShareStockPool...),
	}
	return a
}

// SetFactorSampler injects the HTTP factor sampler used by L2. Without it,
// L2 reports a warning and skips (same fail-visible posture as the old
// missing DataProvider).
func (a *ValidateAgent) SetFactorSampler(s FactorSampler) {
	a.factorSampler = s
}

// SetBacktestRunner overrides the BacktestRunner. Pass nil to disable
// L4 (validateL4 falls back to the legacy warning).
func (a *ValidateAgent) SetBacktestRunner(r BacktestRunner) {
	a.btRunner = r
}

// SetWalkForwardValidator overrides the WalkForwardValidator. Pass
// nil to use a fresh default per call.
func (a *ValidateAgent) SetWalkForwardValidator(w *search.WalkForwardValidator) {
	a.walkForward = w
}

// SetL4Config sets the active L4 window / gap config. Pass nil to
// reset to the package defaults.
func (a *ValidateAgent) SetL4Config(cfg *L4Config) {
	a.l4Cfg = cfg
}

// SetStockPool overrides the default L3 backtest stock pool. Pass nil
// or an empty slice to reset to the A-share default
// (defaultAShareStockPool). This is useful when a caller wants to
// validate a factor against a different universe (e.g. CSI 500
// constituents) without modifying the package default.
//
// S7-P0-3 (ODR-043-3): the pool was previously a hardcoded literal
// inside validateL3 and could not be overridden.
func (a *ValidateAgent) SetStockPool(pool []string) {
	if len(pool) == 0 {
		a.defaultStockPool = append([]string(nil), defaultAShareStockPool...)
		return
	}
	a.defaultStockPool = append([]string(nil), pool...)
}

// l4Config returns the active L4Config, applying package defaults
// to a value copy if no config was set.
func (a *ValidateAgent) l4Config() L4Config {
	if a.l4Cfg == nil {
		return applyL4Defaults(L4Config{})
	}
	return applyL4Defaults(*a.l4Cfg)
}

// Validate runs validation at the specified level.
//
// 没有锁定声明（nil）就走 ValidateWithDeclaration 的「无法校验」分支：
// L3/L4 的回测请求**不会发出**，而不是发一个裸请求去换 core 的 400
// `params_unlocked`。要真跑回测校验，用 ValidateWithDeclaration。
func (a *ValidateAgent) Validate(ctx context.Context, formula string, level ValidationLevel) (*ValidationResult, error) {
	return a.ValidateWithDeclaration(ctx, formula, level, nil)
}

// ValidateWithDeclaration 是带锁定声明的校验入口（V-40.P2 校验腿）。
//
// declaration 是**被校验对象自己的声明**（策略产物 / `skill.SkillSpec.LockedParams`），
// 不是本包的默认值：校验器替策略编一份锁，等于把「锁定」降级成自述，也会把
// 「策略没声明测量口径」这个事实藏起来。声明里缺键、取值不合规 ⇒ 不发请求，
// 结论按 LockStatusUnverifiable 进报告（点名缺哪几个键）。
func (a *ValidateAgent) ValidateWithDeclaration(ctx context.Context, formula string, level ValidationLevel, declaration map[string]interface{}) (*ValidationResult, error) {
	result := &ValidationResult{
		Level:             level,
		Formula:           formula,
		Errors:            []string{},
		Warnings:          []string{},
		lockedDeclaration: declaration,
	}

	// L1: Syntax validation
	if err := a.validateL1(ctx, result); err != nil {
		return result, nil // Return with errors, don't fail
	}

	if level >= L2QuickEval {
		if err := a.validateL2(ctx, result); err != nil {
			return result, nil
		}
	}

	if level >= L3StandardBacktest {
		if err := a.validateL3(ctx, result); err != nil {
			return result, nil
		}
	}

	if level >= L4WalkForward {
		if err := a.validateL4(ctx, result); err != nil {
			return result, nil
		}
	}

	result.Passed = len(result.Errors) == 0 && result.Score > 0
	return result, nil
}

// ValidateGene validates a FactorGene and updates its metrics.
//
// 没有锁定声明（nil）等于「这次 run 没声明测量口径」：level ≥ L3 时会按
// ValidateWithDeclaration 的「无法校验」分支处理，不会发无锁回测请求。
func (a *ValidateAgent) ValidateGene(ctx context.Context, gene *gene_pool.FactorGene, level ValidationLevel) (*ValidationResult, error) {
	return a.ValidateGeneWithDeclaration(ctx, gene, level, nil)
}

// ValidateGeneWithDeclaration 是带锁定声明的基因校验入口（V-40.P2 校验腿）。
//
// declaration 来自调用方的 run 级配置（pipeline：`DiscoveryConfig.LockedParams`），
// 不是本包默认值。
func (a *ValidateAgent) ValidateGeneWithDeclaration(ctx context.Context, gene *gene_pool.FactorGene, level ValidationLevel, declaration map[string]interface{}) (*ValidationResult, error) {
	result, err := a.ValidateWithDeclaration(ctx, gene.Formula, level, declaration)
	if err != nil {
		return nil, err
	}

	// Update gene with validation results
	gene.IC = result.IC
	gene.IR = result.IR
	gene.Turnover = result.Turnover
	gene.Sharpe = result.Sharpe
	gene.Fitness = result.Score

	if result.Passed {
		gene.Status = "validated"
	} else {
		gene.Status = "rejected"
	}

	return result, nil
}

// validateL1 performs syntax validation via core's expression endpoint.
//
// QT-17 S3-c-4：判定来自 `POST /api/expression/validate`（与 core 内
// `(*expression.Expression).Validate()` 同一条实现）。传输失败是**故障**
// （fail-closed），不伪装成「表达式不合法」。
func (a *ValidateAgent) validateL1(ctx context.Context, result *ValidationResult) error {
	if a.validator == nil {
		result.Errors = append(result.Errors, "No expression validator configured for L1 validation")
		return fmt.Errorf("no expression validator")
	}

	verdict, err := a.validator.Validate(ctx, result.Formula)
	if err != nil {
		result.Errors = append(result.Errors, fmt.Sprintf("Validation service error: %v", err))
		return err
	}

	result.Inputs = append([]string(nil), verdict.Inputs...)
	if !verdict.Valid {
		result.Errors = append(result.Errors, fmt.Sprintf("Validation error: %s", verdict.Error))
		return fmt.Errorf("expression is invalid at stage %q", verdict.Stage)
	}

	// Check for common issues
	if len(result.Inputs) == 0 {
		result.Warnings = append(result.Warnings, "Formula has no data inputs (pure literal)")
	}

	result.Score = 1.0 // Base score for valid syntax
	return nil
}

// L2 取数窗口：与 L3 的快速回测同一段（2023 全年）。旧实现用 provider 的
// 「样本数据」，HTTP 化后没有这条腿 —— 取数由 core 的因子计算端点完成。
const (
	l2StartDate = "2023-01-01"
	l2EndDate   = "2024-01-01"
)

// validateL2 performs quick evaluation validation.
//
// QT-17 S3-c-4：表达式求值不再在 agent 进程内做（那要 data provider）。
// 现在由 core 的 `POST /api/factor/compute` 按符号 × 区间返回因子值，
// NaN 比例与方差检查留在本仓（它们是判定逻辑，不是 DSL 语义）。
func (a *ValidateAgent) validateL2(ctx context.Context, result *ValidationResult) error {
	if a.factorSampler == nil {
		result.Warnings = append(result.Warnings, "No factor sampler available for L2 validation")
		return fmt.Errorf("no factor sampler")
	}

	values, err := a.factorSampler.ComputeFactor(ctx, client.ComputeFactorRequest{
		Formula:   result.Formula,
		Symbols:   a.defaultStockPool,
		StartDate: l2StartDate,
		EndDate:   l2EndDate,
	})
	if err != nil {
		result.Errors = append(result.Errors, fmt.Sprintf("Evaluation error: %v", err))
		return err
	}

	// Check for NaN/Inf in results
	nanCount := 0
	totalCount := 0
	for _, series := range values {
		for _, v := range series {
			totalCount++
			if math.IsNaN(v) || math.IsInf(v, 0) {
				nanCount++
			}
		}
	}

	if totalCount > 0 {
		nanRatio := float64(nanCount) / float64(totalCount)
		if nanRatio > 0.5 {
			result.Errors = append(result.Errors, fmt.Sprintf("Too many NaN/Inf values: %.1f%%", nanRatio*100))
		} else if nanRatio > 0.1 {
			result.Warnings = append(result.Warnings, fmt.Sprintf("Elevated NaN/Inf values: %.1f%%", nanRatio*100))
		}
	}

	// Check result variance
	variance := computeVariance(values)
	if variance == 0 {
		result.Errors = append(result.Errors, "Zero variance in factor values")
	} else if variance < 1e-10 {
		result.Warnings = append(result.Warnings, "Very low variance in factor values")
	}

	result.Score = 2.0 // Base score for successful evaluation
	return nil
}

// validateL3 performs standard backtest validation.
//
// P1-12 (ODR-013 Sprint 6): when no btClient is configured we still
// must reach validateL4 — the L4 walk-forward is independently driven
// by the BacktestRunner. We keep the legacy warning for diagnostics
// but do NOT propagate an error (returning nil lets Validate()
// proceed to validateL4).
func (a *ValidateAgent) validateL3(ctx context.Context, result *ValidationResult) error {
	if a.btClient == nil {
		result.Warnings = append(result.Warnings, "No backtest client available for L3 validation")
		result.Score = 3.0
		return nil
	}

	// V-40.P2：锁值只能来自被校验对象的声明。声明不完整 ⇒ 不发请求（发出去
	// 只会换回 400 params_unlocked / locked_params_invalid，把「策略没声明
	// 测量口径」记成「core 拒绝了一次运行」）。
	locked, issues := resolveLockDeclaration(result.lockedDeclaration)
	if len(issues) > 0 {
		result.LockStatus = LockStatusUnverifiable
		result.LockIssues = issues
		result.Errors = append(result.Errors, fmt.Sprintf(
			"无法校验：策略未声明锁定口径（缺少 %s）—— 未发起回测请求",
			strings.Join(issues, "、")))
		return nil
	}
	result.LockStatus = LockStatusLocked
	result.LockedParams = locked

	// Run quick backtest via API.
	// S7-P0-3 (ODR-043-3): use the configurable A-share stock pool
	// (defaultStockPool) instead of the former hardcoded US tickers
	// which could not resolve in the A-share backtest engine.
	// 本金（AD-3）：取调用方声明的值（client.WithInitialCapital），
	// 本层不补默认值 —— 缺声明时 client 会在出网前拒绝并点名。
	initialCapital, _ := client.InitialCapitalFromContext(ctx)
	req := client.BacktestRequest{
		Strategy:       result.Formula,
		StockPool:      a.defaultStockPool,
		StartDate:      "2023-01-01",
		EndDate:        "2024-01-01",
		InitialCapital: initialCapital,
		LockedParams:   locked,
	}

	outcome, err := a.btClient.RunBacktest(ctx, req)
	if err != nil {
		if errors.Is(err, client.ErrLockedParamsDrift) {
			// 锁被覆盖 / 部署口径漂移：不是「参数写错」，重试只会重复踩线。
			result.LockStatus = LockStatusDrift
			result.LockIssues = []string{err.Error()}
			result.Errors = append(result.Errors, fmt.Sprintf("锁定口径漂移（不可重试）：%v", err))
			return err
		}
		if errors.Is(err, client.ErrLockedParamsMissing) || errors.Is(err, client.ErrLockedParamsInvalid) {
			// 我们确实带了锁，core 仍判「没锁 / 锁不合规」：这份声明不足以
			// 构成可校验的锁，结论是「无法校验」而不是一次失败的运行。
			result.LockStatus = LockStatusUnverifiable
			result.LockIssues = []string{err.Error()}
			result.Errors = append(result.Errors, fmt.Sprintf("无法校验：core 拒绝了这份锁定口径：%v", err))
			return err
		}
		result.Warnings = append(result.Warnings, fmt.Sprintf("Backtest failed: %v", err))
		result.Score = 3.0
		return err
	}

	// OBS-01-R2-A：判据是 status，不是「Result 非 nil 就算成」。
	// invalid 以前会走到下面那段——引擎已经判它无效，L2 却照抄 SharpeRatio 加分。
	if !outcome.Succeeded() {
		result.Warnings = append(result.Warnings, fmt.Sprintf(
			"Backtest 未通过（status=%s，invalid_reasons=%v）", outcome.Status, outcome.InvalidReasons()))
		result.Score = 3.0
		return nil
	}

	result.Sharpe = outcome.Result.SharpeRatio
	result.Score = 3.0 + outcome.Result.SharpeRatio

	return nil
}

// validateL4 performs walk-forward validation.
//
// P1-12 (ODR-013 Sprint 6): replaced the previous stub with an actual
// walk-forward loop. The fail-gate is the SharpeGap: when
// (ISSharpe - OOSSharpe) / |ISSharpe| exceeds L4Config.SharpeGapLimit
// (default 0.30), the result is marked as failed with a clear error.
//
// Backward compatibility: when no BacktestRunner is configured
// (agent built via NewValidateAgent without SetBacktestRunner), the
// legacy warning is preserved so existing call-sites that pass nil
// to L4 still get a non-fatal result.
func (a *ValidateAgent) validateL4(ctx context.Context, result *ValidationResult) error {
	if a.btRunner == nil {
		result.Warnings = append(result.Warnings,
			"L4 validation requires BacktestRunner (use NewValidateAgentWithBacktest or SetBacktestRunner)")
		result.Score = 4.0
		return nil
	}

	// V-40.P2：L3 已经就锁定口径下过结论（无法校验 / 漂移）时不再重跑回测，
	// 避免用同一个坏口径再打一遍 core，也避免同一条结论在报告里出现两次。
	switch result.LockStatus {
	case LockStatusUnverifiable, LockStatusDrift:
		result.Warnings = append(result.Warnings, fmt.Sprintf(
			"L4 跳过：锁定口径已在 L3 判定为 %s", result.LockStatus))
		return nil
	}

	locked, issues := resolveLockDeclaration(result.lockedDeclaration)
	if len(issues) > 0 {
		result.LockStatus = LockStatusUnverifiable
		result.LockIssues = issues
		result.Errors = append(result.Errors, fmt.Sprintf(
			"无法校验：策略未声明锁定口径（缺少 %s）—— 未发起 walk-forward 回测",
			strings.Join(issues, "、")))
		return nil
	}
	result.LockStatus = LockStatusLocked
	result.LockedParams = locked

	cfg := a.l4Config()
	outcome, err := a.runWalkForward(ctx, result.Formula, cfg, locked)
	if err != nil {
		if errors.Is(err, client.ErrLockedParamsDrift) {
			// 锁被覆盖 / 配置漂移：分类 drift、不可重试，且不能退化成一条 warning。
			result.LockStatus = LockStatusDrift
			result.LockIssues = []string{err.Error()}
			result.Errors = append(result.Errors, fmt.Sprintf("锁定口径漂移（不可重试）：%v", err))
			return err
		}
		result.Errors = append(result.Errors, fmt.Sprintf("L4 walk-forward failed: %v", err))
		result.Score = 4.0
		return err
	}

	// Populate the L4 fields on the result for downstream consumers
	// (UI dashboard, gene pool, pipeline orchestrator).
	result.ISSharpe = outcome.ISSharpe
	result.OOSSharpe = outcome.OOSSharpe
	result.SharpeGap = outcome.SharpeGap
	result.Robustness = outcome.Robustness
	result.OverfitRisk = outcome.OverfitRisk
	result.WindowCount = len(outcome.Windows)

	// Score: base 4.0 (passed L4) plus the better of (OOS, IS) but
	// capped so a high IS Sharpe can't mask a high gap.
	sharpe := outcome.OOSSharpe
	if outcome.ISSharpe < outcome.OOSSharpe {
		sharpe = outcome.ISSharpe
	}
	result.Score = 4.0 + math.Max(0, sharpe)

	// P1-12 fail-gate: Sharpe degradation > configured limit.
	if outcome.SharpeGap > outcome.Limit {
		result.Errors = append(result.Errors, fmt.Sprintf(
			"P1-12 fail-gate: IS/OOS Sharpe gap %.2f%% exceeds limit %.2f%% (IS=%.3f, OOS=%.3f, risk=%s)",
			outcome.SharpeGap*100, outcome.Limit*100, outcome.ISSharpe, outcome.OOSSharpe, outcome.OverfitRisk,
		))
		result.Passed = false
		// Keep the warnings array for non-fatal diagnostics
		result.Warnings = append(result.Warnings, fmt.Sprintf(
			"Walk-forward robustness %.2f across %d window(s)",
			outcome.Robustness, len(outcome.Windows),
		))
		return nil
	}

	result.Passed = len(result.Errors) == 0 && result.Score > 0
	return nil
}

// computeVariance calculates the sample (n-1) variance of all finite
// evaluation results across runs.
//
// The NaN/Inf filter is preserved here (legacy behaviour) and the
// remaining math is delegated to pkg/statistics (ODR-013 P1-21).
func computeVariance(results map[string][]float64) float64 {
	var allValues []float64
	for _, values := range results {
		for _, v := range values {
			if !math.IsNaN(v) && !math.IsInf(v, 0) {
				allValues = append(allValues, v)
			}
		}
	}
	return statistics.SampleVariance(allValues)
}

// ComputeFitness calculates a composite fitness score.
func (a *ValidateAgent) ComputeFitness(ic, ir, turnover, sharpe float64) float64 {
	// Composite fitness: higher IC, higher IR, lower turnover, higher Sharpe
	// Normalize each component
	icScore := math.Max(0, ic) * 100              // IC typically 0.01-0.1
	irScore := math.Max(0, ir) * 50               // IR typically 0.1-1.0
	turnoverScore := math.Max(0, 1-turnover) * 20 // Lower turnover is better
	sharpeScore := math.Max(0, sharpe) * 30       // Sharpe typically 0.5-2.0

	fitness := icScore + irScore + turnoverScore + sharpeScore
	return math.Min(fitness, 100.0) // Cap at 100
}

// BatchValidate validates multiple genes at once.
func (a *ValidateAgent) BatchValidate(ctx context.Context, genes []*gene_pool.FactorGene, level ValidationLevel) ([]*ValidationResult, error) {
	var results []*ValidationResult

	for _, gene := range genes {
		result, err := a.ValidateGene(ctx, gene, level)
		if err != nil {
			// Continue with other genes even if one fails
			result = &ValidationResult{
				Level:   level,
				Passed:  false,
				Formula: gene.Formula,
				Errors:  []string{fmt.Sprintf("Validation error: %v", err)},
			}
		}
		results = append(results, result)
	}

	return results, nil
}
