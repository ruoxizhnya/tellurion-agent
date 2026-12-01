// Package builtin contains the default set of Tool implementations
// shipped with tellurion. Each Tool wraps an existing capability
// (backtest runner, factor client, data-service HTTP client, strategy
// registry) into the tools.Tool interface so it can be discovered and
// invoked via the /api/tools HTTP API.
//
// These implementations live in a subpackage (rather than in
// pkg/ai/tools/ itself) to keep pkg/ai/tools/ a pure interfaces+Registry
// package with no reverse dependencies on pkg/ai, pkg/strategy, or
// pkg/domain.
package builtin

import (
	"context"
	"fmt"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"tellurion-agent/pkg/ai/client"
	"tellurion-agent/pkg/ai/tools"
	"tellurion-agent/pkg/aistore"
)

// BacktestTool wraps a contracts.BacktestRunner into a tools.Tool.
//
// It is the "coexistence adapter" described in S7-P3-3 D4: the
// existing BacktestRunner interface (used by pkg/ai/agents/ValidateAgent
// and pkg/ai/pipeline.Pipeline) is left untouched, and this Tool
// simply delegates Execute → RunBacktest. This means:
//
//   - Existing agents keep working without modification.
//   - The HTTP API (POST /api/tools/backtest.run) exposes the same
//     capability to external agents.
//   - When pkg/ai/agents/ is eventually removed (S7-P3-7), the
//     BacktestRunner interface can be deleted and BacktestTool can
//     hold a direct HTTP client instead — but that's a future decision.
//
// Tool name: "backtest.run"
// Input: strategy_name, stock_pool, start_date, end_date（策略与区间）
//   - fill_timing / slippage_rate / commission_rate（**测量口径，必须锁定**）
//
// Output: *domain.BacktestResult (JSON-serializable)
//
// V-40：core 的回测入口要求每次请求都带 `locked_params` 且与实际口径逐项
// 相等（否则 400）。这里的三个口径键就是那份声明：本工具**产生**它并随请求
// 下发，取值只来自调用参数（由 SkillSpec.LockedParams 合成），工具层不代填
// 默认值 —— 一份工具自带的默认值会让「锁定」变成没人校验的自述。
type BacktestTool struct {
	runner contracts.BacktestRunner
	// recorder 是实验日志落点（nil = 只跑不记账）。接上后每次调用都写一行
	// ai.experiments，累计计数由此派生。
	recorder ExperimentRecorder
}

// LockedBacktestRunner 是「能携带参数锁定块」的回测执行体。
//
// contracts.BacktestRunner 的签名冻结在契约仓（四契约之一），不接受锁定块；
// 需要下发锁的调用走这个扩展面。只实现 contracts.BacktestRunner 的执行体在
// 本工具下会被**拒绝**（fail-closed）：没有锁定块的回测请求发出去也只会被
// core 以 400 params_unlocked 打回。
type LockedBacktestRunner interface {
	RunBacktestWithLockedParams(
		ctx context.Context,
		strategyName string,
		stockPool []string,
		startDate, endDate string,
		locked client.LockedParams,
	) (*domain.BacktestResult, error)
}

// lockedParamKeys 是本工具要求技能锁定的三个测量口径键。
//
// 顺序与 core 的 wire 块一致（成交时点 → 滑点 → 佣金），拒绝信息里点名时
// 也按这个顺序出现。
var lockedParamKeys = []string{"fill_timing", "slippage_rate", "commission_rate"}

// LockedParamKeys 实现 tools.LockedParamKeysProvider：让技能宿主在执行前
// 检查 SkillSpec.LockedParams 是否声明了这三个键。
func (t *BacktestTool) LockedParamKeys() []string {
	out := make([]string, len(lockedParamKeys))
	copy(out, lockedParamKeys)
	return out
}

// Compile-time assertions that BacktestTool satisfies the Tool facets.
var (
	_ tools.ToolCore        = (*BacktestTool)(nil)
	_ tools.SchemaProvider  = (*BacktestTool)(nil)
	_ tools.Executable      = (*BacktestTool)(nil)
	_ tools.Tool            = (*BacktestTool)(nil)
	_ tools.NetworkDeclarer = (*BacktestTool)(nil)
)

// DeclareNetwork 声明本工具的出网目标：runner 背后的 core 分析服务，
// 以及 universe 别名解析用到的 data 读面。
func (t *BacktestTool) DeclareNetwork() []tools.NetworkTarget {
	return networkTargetsOf(t.runner)
}

// NewBacktestTool constructs a BacktestTool that delegates to runner.
// Panics if runner is nil — a Tool with no delegate is a programming
// bug, not a runtime condition, and we want to fail loud at wiring
// time (in main.go) rather than return a confusing error on every
// Execute call.
func NewBacktestTool(runner contracts.BacktestRunner) *BacktestTool {
	if runner == nil {
		panic("builtin: NewBacktestTool called with nil runner")
	}
	return &BacktestTool{runner: runner}
}

// WithExperimentRecorder 接上实验日志落点。nil 合法，等价于不记账
// （测试 / 未连库的部署形态）；显式判空放在调用侧，避免 typed-nil 接口。
func (t *BacktestTool) WithExperimentRecorder(rec ExperimentRecorder) *BacktestTool {
	t.recorder = rec
	return t
}

// Name returns the tool's HTTP-safe identifier.
func (t *BacktestTool) Name() string { return "backtest.run" }

// Description returns a human-readable summary for the discovery API.
func (t *BacktestTool) Description() string {
	return "Run a backtest of a named strategy over a stock pool and date range. Returns performance metrics (returns, Sharpe, drawdown, win rate), portfolio equity curve, and trade list."
}

// Parameters returns the input schema in stable order (required first).
func (t *BacktestTool) Parameters() []tools.Parameter {
	return []tools.Parameter{
		{
			Name:        "strategy_name",
			Type:        "string",
			Description: "Name of a previously-registered strategy (see strategy.list / strategy.get). Example: 'momentum', 'dual_momentum'.",
			Required:    true,
		},
		{
			Name:        "stock_pool",
			Type:        "[]string",
			Description: "List of stock symbols to trade, e.g. [\"000001.SZ\", \"600000.SH\"]. Use strategy.list to discover universe codes.",
			Required:    true,
		},
		{
			Name:        "start_date",
			Type:        "string",
			Description: "Backtest start date in YYYY-MM-DD format. Inclusive.",
			Required:    true,
		},
		{
			Name:        "end_date",
			Type:        "string",
			Description: "Backtest end date in YYYY-MM-DD format. Inclusive.",
			Required:    true,
		},
		{
			Name:        "fill_timing",
			Type:        "string",
			Description: "Locked fill caliber: \"next_open\" (decide at close, fill next open) or \"same_close\". Must match this deployment's effective caliber — core refuses with 400 locked_params_drift otherwise.",
			Required:    true,
		},
		{
			Name:        "slippage_rate",
			Type:        "float",
			Description: "Locked slippage actually used by the matcher (e.g. 0.001). Must equal the effective value; zero is a legitimate zero-cost caliber.",
			Required:    true,
		},
		{
			Name:        "commission_rate",
			Type:        "float",
			Description: "Locked commission actually applied (e.g. 0.0003). Must equal the effective value.",
			Required:    true,
		},
	}
}

// OutputSchema describes the returned *domain.BacktestResult.
//
// We list only the top-level scalar fields an agent most commonly
// consumes; PortfolioValues and Trades are arrays and are described
// in the Description rather than enumerated.
func (t *BacktestTool) OutputSchema() tools.OutputSchema {
	return tools.OutputSchema{
		Type:        "object",
		Description: "Backtest performance report. Contains scalar metrics, a portfolio_values equity curve array, and a trades array.",
		Fields: []tools.OutputField{
			{Name: "total_return", Type: "float", Description: "Cumulative return over the period (e.g. 0.15 = +15%)."},
			{Name: "annual_return", Type: "float", Description: "Annualized return."},
			{Name: "sharpe_ratio", Type: "float", Description: "Risk-adjusted return (annualized)."},
			{Name: "sortino_ratio", Type: "float", Description: "Downside-adjusted Sharpe."},
			{Name: "max_drawdown", Type: "float", Description: "Peak-to-trough drawdown (negative, e.g. -0.12 = -12%)."},
			{Name: "win_rate", Type: "float", Description: "Fraction of winning trades (0..1)."},
			{Name: "total_trades", Type: "int", Description: "Number of closed trades."},
			{Name: "portfolio_values", Type: "array", Description: "Daily portfolio equity curve."},
			{Name: "trades", Type: "array", Description: "List of executed trades with entry/exit prices."},
		},
	}
}

// Execute validates args, delegates to BacktestRunner.RunBacktest, and
// returns the *domain.BacktestResult. Missing or wrong-typed required
// parameters return ErrInvalidArgs (wrapped with the field name).
func (t *BacktestTool) Execute(ctx context.Context, args map[string]interface{}) (interface{}, error) {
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
	// 三个测量口径键：缺任何一个都不发请求（core 会 400 params_unlocked，
	// 但那时已经多了一次出网，而且错误落点从「技能声明缺锁」漂成「core 拒绝」）。
	locked, err := requireLockedParams(args)
	if err != nil {
		return nil, err
	}

	lockedRunner, ok := t.runner.(LockedBacktestRunner)
	if !ok {
		return nil, fmt.Errorf(
			"backtest.run: 执行体 %T 不接受 locked_params —— 没有锁定参数的回测请求不会被发出", t.runner)
	}

	// 参数已校验通过、马上就要真跑 —— 这才是「一次实验」的起点。失败的执行
	// 同样要留行（CompleteExperiment 落 failed），否则分母只会记录成功的那些。
	expID := startToolExperiment(ctx, t.recorder, t.Name(), strategyName, map[string]any{
		"strategy_name": strategyName,
		"stock_pool":    stockPool,
		"start_date":    startDate,
		"end_date":      endDate,
	})

	result, err := lockedRunner.RunBacktestWithLockedParams(ctx, strategyName, stockPool, startDate, endDate, locked)
	if err != nil {
		finishToolExperiment(ctx, t.recorder, expID, nil, err.Error())
		// Propagate the runner's error verbatim — callers use errors.Is
		// to distinguish "not registered" (strategy not found) from
		// "execution failed" (data missing, etc.). We do NOT wrap with
		// ErrInvalidArgs here because the args were valid; the failure
		// is downstream.
		return nil, fmt.Errorf("backtest.run: %w", err)
	}
	var metrics *aistore.ExperimentMetrics
	if result != nil {
		metrics = &aistore.ExperimentMetrics{
			SharpeRatio: result.SharpeRatio,
			TotalReturn: result.TotalReturn,
			TotalTrades: result.TotalTrades,
		}
	}
	finishToolExperiment(ctx, t.recorder, expID, metrics, "")
	return result, nil
}

// ─── arg-extraction helpers ───────────────────────────────────────────
//
// These are shared across all builtin Tools. They enforce the type
// contract declared by Parameter.Type and return ErrInvalidArgs
// (wrapped with the field name) on failure. Keeping them unexported
// and in this package means each Tool's Execute stays declarative.

// requireString extracts a required string field from args.
func requireString(args map[string]interface{}, field string) (string, error) {
	v, ok := args[field]
	if !ok {
		return "", fmt.Errorf("%w: missing required field %q", tools.ErrInvalidArgs, field)
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("%w: field %q must be a string, got %T", tools.ErrInvalidArgs, field, v)
	}
	if s == "" {
		return "", fmt.Errorf("%w: field %q must not be empty", tools.ErrInvalidArgs, field)
	}
	return s, nil
}

// requireStringSlice extracts a required []string field from args.
// Accepts both []string and []interface{} of strings (the latter is
// what json.Unmarshal produces for a JSON array).
func requireStringSlice(args map[string]interface{}, field string) ([]string, error) {
	v, ok := args[field]
	if !ok {
		return nil, fmt.Errorf("%w: missing required field %q", tools.ErrInvalidArgs, field)
	}
	switch s := v.(type) {
	case []string:
		if len(s) == 0 {
			return nil, fmt.Errorf("%w: field %q must not be empty", tools.ErrInvalidArgs, field)
		}
		return s, nil
	case []interface{}:
		out := make([]string, 0, len(s))
		for i, item := range s {
			str, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("%w: field %q[%d] must be a string, got %T", tools.ErrInvalidArgs, field, i, item)
			}
			out = append(out, str)
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("%w: field %q must not be empty", tools.ErrInvalidArgs, field)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("%w: field %q must be a []string, got %T", tools.ErrInvalidArgs, field, v)
	}
}

// requireFloat extracts a required float64 field from args.
// Accepts float64 and int (json.Unmarshal may produce int for
// whole numbers).
func requireFloat(args map[string]interface{}, field string) (float64, error) {
	v, ok := args[field]
	if !ok {
		return 0, fmt.Errorf("%w: missing required field %q", tools.ErrInvalidArgs, field)
	}
	switch f := v.(type) {
	case float64:
		return f, nil
	case int:
		return float64(f), nil
	case int64:
		return float64(f), nil
	default:
		return 0, fmt.Errorf("%w: field %q must be a float, got %T", tools.ErrInvalidArgs, field, v)
	}
}

// optionalString extracts an optional string field; returns "" if absent.
func optionalString(args map[string]interface{}, field string) (string, error) {
	v, ok := args[field]
	if !ok {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("%w: field %q must be a string, got %T", tools.ErrInvalidArgs, field, v)
	}
	return s, nil
}

// optionalFloat extracts an optional float64 field; returns 0 if absent.
func optionalFloat(args map[string]interface{}, field string) (float64, error) {
	v, ok := args[field]
	if !ok {
		return 0, nil
	}
	switch f := v.(type) {
	case float64:
		return f, nil
	case int:
		return float64(f), nil
	case int64:
		return float64(f), nil
	default:
		return 0, fmt.Errorf("%w: field %q must be a float, got %T", tools.ErrInvalidArgs, field, v)
	}
}

// optionalInt extracts an optional int field; returns defaultVal if absent.
// Accepts int, int64, and float64 (json.Unmarshal produces float64 for all
// numbers — a whole-number float is accepted and truncated to int).
func optionalInt(args map[string]interface{}, field string, defaultVal int) (int, error) {
	v, ok := args[field]
	if !ok {
		return defaultVal, nil
	}
	switch n := v.(type) {
	case int:
		return n, nil
	case int64:
		return int(n), nil
	case float64:
		return int(n), nil
	default:
		return 0, fmt.Errorf("%w: field %q must be an int, got %T", tools.ErrInvalidArgs, field, v)
	}
}

// optionalIntPtr extracts an optional int field; returns nil if absent.
//
// 与 optionalInt 的区别是**不代填默认值**：三态字段（contracts AD-5 的窗口参数）
// 必须让「没填」与「填了 0」在结构上分开 —— 代填默认值会把用户显式写的 0 悄悄
// 吞成 250，正是 AD-5 要消灭的那类静默兜底。类型口径与 optionalInt 一致。
func optionalIntPtr(args map[string]interface{}, field string) (*int, error) {
	v, ok := args[field]
	if !ok || v == nil {
		return nil, nil
	}
	switch n := v.(type) {
	case int:
		out := n
		return &out, nil
	case int64:
		out := int(n)
		return &out, nil
	case float64:
		out := int(n)
		return &out, nil
	default:
		return nil, fmt.Errorf("%w: field %q must be an int, got %T", tools.ErrInvalidArgs, field, v)
	}
}

// requireInt extracts a required int field. 缺失即报错 —— 用于「必须由调用方
// 显式给出、不许代填默认值」的参数（例如 walk-forward 的隔离带）。
// 类型口径与 optionalInt 一致（int / int64 / float64）。
func requireInt(args map[string]interface{}, field string) (int, error) {
	v, ok := args[field]
	if !ok {
		return 0, fmt.Errorf("%w: missing required field %q", tools.ErrInvalidArgs, field)
	}
	switch n := v.(type) {
	case int:
		return n, nil
	case int64:
		return int(n), nil
	case float64:
		return int(n), nil
	default:
		return 0, fmt.Errorf("%w: field %q must be an int, got %T", tools.ErrInvalidArgs, field, v)
	}
}

// optionalStringSlice extracts an optional []string field; returns nil if
// absent. Accepts both []string and []interface{} of strings (the latter is
// what json.Unmarshal produces for a JSON array). Returns an empty (non-nil)
// slice if the field is present but empty — callers should check len().
func optionalStringSlice(args map[string]interface{}, field string) ([]string, error) {
	v, ok := args[field]
	if !ok {
		return nil, nil
	}
	switch s := v.(type) {
	case []string:
		return s, nil
	case []interface{}:
		out := make([]string, 0, len(s))
		for i, item := range s {
			str, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("%w: field %q[%d] must be a string, got %T", tools.ErrInvalidArgs, field, i, item)
			}
			out = append(out, str)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("%w: field %q must be a []string, got %T", tools.ErrInvalidArgs, field, v)
	}
}
