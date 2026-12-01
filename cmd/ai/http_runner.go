package main

// HTTP 回测 / walk-forward 适配器（QT-17 S3-c-3）。
//
// 本进程不再装配 backtest.Engine：回测只有一条路 —— 提交给 core 的
// `POST /api/backtest` / `POST /api/walkforward`（D24 粗粒度动作）。
// 逐 bar 执行仍在 core 进程内，agent 一次请求覆盖整段区间。
//
// 两个适配器都实现**窄接口**（contracts.BacktestRunner / builtin.WalkForwardRunner），
// 让 pipeline / copilot / explore / tools 不需要认识具体引擎。

import (
	"context"
	"fmt"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"tellurion-agent/pkg/ai/client"
	"tellurion-agent/pkg/ai/tools"
	"tellurion-agent/pkg/ai/tools/builtin"
)

// ── universe → 显式股票池 ────────────────────────────────────────────
//
// core 的 `index_code` 展开已随数据面退役（SVC-CORE-DATA-RETIRE）：本仓
// 不再把 `csi300` 塞进 index_code，而是在出网前经 StockPoolResolver 换成
// 显式成分股。解析失败直接返回错误 —— 不发请求，也就不会静默 400。

// ── 回测 ──────────────────────────────────────────────────────────────

// HTTPBacktestRunner 实现 contracts.BacktestRunner。
type HTTPBacktestRunner struct {
	c *client.BacktestClient
	// pools 把 universe 解析成显式股票池。它是本进程唯一的回测出网点，
	// 因此也是「别名解析」唯一该落的地方。
	pools *StockPoolResolver
}

// NewHTTPBacktestRunner 构造 HTTP 回测适配器。nil 依赖是装配错误，fail loud。
func NewHTTPBacktestRunner(c *client.BacktestClient, pools *StockPoolResolver) *HTTPBacktestRunner {
	if c == nil {
		panic("cmd/ai: NewHTTPBacktestRunner called with nil BacktestClient")
	}
	if pools == nil {
		panic("cmd/ai: NewHTTPBacktestRunner called with nil StockPoolResolver")
	}
	return &HTTPBacktestRunner{c: c, pools: pools}
}

// RunBacktest 实现 contracts.BacktestRunner（无策略参数）。
//
// 判据与旧进程内适配器一致：completed 与 invalid 都返回结果（invalid 的
// `InvalidReasons` 由 pipeline 判成失败并原样展示）；failed / 传输错误才返回
// error。这样 `backtest.run` 工具与 pipeline 看到的三值语义逐字节不变。
func (r *HTTPBacktestRunner) RunBacktest(ctx context.Context, strategyName string, stockPool []string, startDate, endDate string) (*domain.BacktestResult, error) {
	return r.run(ctx, strategyName, nil, stockPool, startDate, endDate, nil)
}

// RunBacktestWithLockedParams 实现 builtin.LockedBacktestRunner：把技能声明的
// 测量口径随请求下发。
//
// 锁值原样透传，不做默认值、不做「缺了就省略」：core 的闸门要求声明值与
// 实际口径逐项相等，少一项就会被 400 locked_params_invalid 打回。
func (r *HTTPBacktestRunner) RunBacktestWithLockedParams(
	ctx context.Context,
	strategyName string,
	stockPool []string,
	startDate, endDate string,
	locked client.LockedParams,
) (*domain.BacktestResult, error) {
	return r.run(ctx, strategyName, nil, stockPool, startDate, endDate, &locked)
}

// RunBacktestWithParams 实现 pipeline.StrategyParamsRunner（QT-20）。
//
// 表达式策略在本仓已无本地注册表：pipeline 提交 strategy=expression_template
// + strategy_params，由 core 的清单默认 ⊕ 覆写解析出生效参数。
func (r *HTTPBacktestRunner) RunBacktestWithParams(
	ctx context.Context,
	strategyName string,
	strategyParams map[string]any,
	stockPool []string,
	startDate, endDate string,
) (*domain.BacktestResult, error) {
	return r.run(ctx, strategyName, strategyParams, stockPool, startDate, endDate, nil)
}

func (r *HTTPBacktestRunner) run(
	ctx context.Context,
	strategyName string,
	strategyParams map[string]any,
	stockPool []string,
	startDate, endDate string,
	locked *client.LockedParams,
) (*domain.BacktestResult, error) {
	// 解析失败即返回：把未解析的 universe 发出去，只会换回一个看不出根因的
	// invalid / 400，而根因（别名解析不出来）本来可以在这里说清楚。
	pool, err := r.pools.Resolve(ctx, stockPool, startDate, endDate)
	if err != nil {
		return nil, err
	}
	// 本金（AD-3）：本层只搬运 pipeline 从 YAML 声明下传的那份值，不补默认值。
	// 没声明时这里拿到 0，client.RunBacktest 会在出网前拒绝并点名缺什么 ——
	// 工具侧（backtest.run 直接调这个适配器）没有 YAML，走的就是这条 fail-closed。
	initialCapital, _ := client.InitialCapitalFromContext(ctx)
	// 锁定口径（V-40.P2 · 候选 A）：工具侧走显式参数（技能声明），pipeline 侧
	// 走 ctx 声明通道（它从策略 YAML 派生锁）。两条路都不在这里补默认值：
	// 都没有就是 nil，请求照发、core 会以 400 params_unlocked 拒绝。
	if locked == nil {
		if declared, ok := client.LockedParamsFromContext(ctx); ok {
			locked = &declared
		}
	}
	req := client.BacktestRequest{
		Strategy:       strategyName,
		StockPool:      pool,
		StartDate:      startDate,
		EndDate:        endDate,
		InitialCapital: initialCapital,
		StrategyParams: strategyParams,
		LockedParams:   locked,
	}

	outcome, err := r.c.RunBacktest(ctx, req)
	if err != nil {
		return nil, err
	}
	if outcome.Status == client.StatusFailed {
		return nil, fmt.Errorf("backtest failed: %s", outcome.Error)
	}
	if outcome.Result == nil {
		// 作业态（pending/running）或未知状态：没有结果可交，不能编一份零值。
		return nil, fmt.Errorf("backtest 没有可用的结果（status=%q, job_id=%q）", outcome.Status, outcome.JobID)
	}
	return outcome.Result, nil
}

// ── walk-forward ───────────────────────────────────────────────────────

// HTTPWalkForwardRunner 实现 builtin.WalkForwardRunner。
type HTTPWalkForwardRunner struct {
	c *client.BacktestClient
}

// NewHTTPWalkForwardRunner 构造 HTTP walk-forward 适配器。
func NewHTTPWalkForwardRunner(c *client.BacktestClient) *HTTPWalkForwardRunner {
	if c == nil {
		panic("cmd/ai: NewHTTPWalkForwardRunner called with nil BacktestClient")
	}
	return &HTTPWalkForwardRunner{c: c}
}

// NetworkTargets 返回本 runner 的出网声明（只打 core 分析服务）。
func (r *HTTPWalkForwardRunner) NetworkTargets() []tools.NetworkTarget {
	return r.c.NetworkTargets()
}

// NetworkTargets 返回一次回测可能触达的目标：core 分析服务 + 别名解析用的
// data 服务（universe 是别名时，runner 会先打 data 再打 core）。
func (r *HTTPBacktestRunner) NetworkTargets() []tools.NetworkTarget {
	targets := append([]tools.NetworkTarget(nil), r.c.NetworkTargets()...)
	return append(targets, r.pools.NetworkTargets()...)
}

// RunWalkForward 实现 builtin.WalkForwardRunner。
// core 的 DTO 没有 index_code：与旧进程内适配器一致，stockPool 原样提交。
// band 来自调用方显式输入，这里不补默认值；core 缺隔离带会 400（无报告）。
func (r *HTTPWalkForwardRunner) RunWalkForward(
	ctx context.Context,
	strategyName string,
	stockPool []string,
	startDate, endDate string,
	params domain.WalkForwardParams,
	band builtin.PurgeEmbargo,
) (*builtin.WalkForwardOutcome, error) {
	outcome, err := r.c.RunWalkForward(ctx, client.WalkForwardRequest{
		Strategy:          strategyName,
		StockPool:         stockPool,
		StartDate:         startDate,
		EndDate:           endDate,
		WalkForwardParams: params,
		PurgeEmbargo: client.PurgeEmbargo{
			PurgeDays:   band.PurgeDays,
			EmbargoDays: band.EmbargoDays,
		},
	})
	if err != nil {
		return nil, err
	}
	return &builtin.WalkForwardOutcome{
		Report:         outcome.Report,
		LeakageControl: toBuiltinLeakageControl(outcome.LeakageControl),
	}, nil
}

// toBuiltinLeakageControl 把线上自证块映射成工具层的窄类型。
// nil 原样返回 nil —— 「响应里没有自证块」必须一路传到工具层按未锁定处理，
// 不能在这里补一个默认「有效」的空块。
func toBuiltinLeakageControl(c *client.WalkForwardLeakageControl) *builtin.LeakageControl {
	if c == nil {
		return nil
	}
	return &builtin.LeakageControl{
		PurgeEmbargo: builtin.PurgeEmbargoAttestation{
			PurgeDays:   c.PurgeEmbargo.PurgeDays,
			EmbargoDays: c.PurgeEmbargo.EmbargoDays,
			GapDays:     c.PurgeEmbargo.GapDays,
			Source:      c.PurgeEmbargo.Source,
		},
		TestWindowLock: builtin.TestWindowLockAttestation{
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
}
