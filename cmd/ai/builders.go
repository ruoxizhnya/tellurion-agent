package main

// AI 侧装配 builder —— 自 core pkg/bootstrap 随阶段 2 迁入（逐字搬运 +
// copilot.CopilotService → copilot.CopilotService 改名）。这些 builder
// import pkg/ai，必须住在 agent 仓（core 侧对 AI 层零依赖的不变量由
// core 的 repoguard ai_boundary 钉住）。

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"github.com/ruoxizhnya/tellurion-contracts/engine"
	"github.com/ruoxizhnya/tellurion-kit/sandbox/runner"
	"github.com/ruoxizhnya/tellurion-kit/sandbox/staticcheck"
	"github.com/spf13/viper"
	"tellurion-agent/pkg/ai"
	"tellurion-agent/pkg/ai/budget"
	"tellurion-agent/pkg/ai/client"
	"tellurion-agent/pkg/ai/intent"
	"tellurion-agent/pkg/ai/pipeline"
	"tellurion-agent/pkg/ai/tools"
	"tellurion-agent/pkg/ai/tools/builtin"
	yamlgen "tellurion-agent/pkg/ai/yaml"
	"tellurion-agent/pkg/aistore"
	"tellurion-agent/pkg/copilot"
)

// newLLMClient 构造接了日累计预算闸的 LLM client。
//
// 闸的累计值由 ai.ai_costs 派生，进程重启后从库里重读 —— 这是「删掉持久化、
// 靠重启绕过闸」必须失败的物理依据。store 为 nil 时退回不带闸的客户端，
// 只在降级装配里出现（正常启动期 store 非 nil，否则进程已退出）。
func newLLMClient(store *aistore.Store) *ai.Client {
	if store == nil {
		return ai.NewClient()
	}
	return ai.NewClientWithBudget(budget.NewGateFromEnv(store))
}

// budgetedLLMClient 从 sink 上探账本能力：*aistore.Store 既能当实验日志
// 落点，也能当日累计成本账本。探不到就退回不带闸的客户端。
func budgetedLLMClient(sink pipeline.ExperimentSink) *ai.Client {
	if ledger, ok := sink.(budget.Ledger); ok {
		return ai.NewClientWithBudget(budget.NewGateFromEnv(ledger))
	}
	return ai.NewClient()
}

// buildPipeline 构造 pipeline，并把其中的 LLM 调用（意图解析、代码修正）
// 收口到同一个预算闸上。
//
// 只换 p.aiClient 不够：意图解析器持有自己的客户端，而那条路径才是每次流水线
// 最先花的钱。所以账本可用时用 NewPipelineWithDeps 一次性换掉解析器与客户端。
func buildPipeline(sink pipeline.ExperimentSink, opts ...pipeline.PipelineOption) *pipeline.Pipeline {
	if _, ok := sink.(budget.Ledger); !ok {
		return pipeline.NewPipeline(opts...)
	}
	c := budgetedLLMClient(sink)
	return pipeline.NewPipelineWithDeps(intent.NewParserWithClient(c), yamlgen.NewGenerator(), c, opts...)
}

// ── 来自 core pkg/bootstrap/copilot.go（AI 拆仓阶段 2 随迁，逐字搬运）──

// StaticCheckAdapter 实现 strategy.CodeChecker，委托给
// internal/sandbox/staticcheck。S7-P1-2（ODR-043）：定义在装配根，
// 使 pkg/strategy 不 import internal/sandbox —— 反向依赖在这里断。
type StaticCheckAdapter struct{}

// CheckOrError 实现 strategy.CodeChecker。
func (StaticCheckAdapter) CheckOrError(code string) error {
	return staticcheck.CheckOrError(code)
}

// SandboxRunnerAdapter 实现 strategy.BuildExecutor，委托给
// internal/sandbox/runner。Runner 以 30s 超时 + 1GiB 内存上限构造一次并
// 复用（Sprint 6 P1-11 / ODR-020）；Runner 除配置外无状态，复用安全。
type SandboxRunnerAdapter struct {
	r *runner.Runner
}

// envAllowUnenforcedSandboxLimits 是在无法强制资源限额的平台（当前是
// Windows，没有 setrlimit(2)）上运行 copilot build 沙箱的逃生舱。
//
// 没有它 runner 会 FAIL CLOSED：要了下面限额的构建直接被拒，而不是无界
// 运行。要点在于 —— 一个静默无上限的子进程比没有子进程更糟，因为下游
// 没人知道保护缺了。
//
// 部署环境绝不许设它。POSIX 上没有必要：限额在子进程内部强制。
const envAllowUnenforcedSandboxLimits = "SANDBOX_ALLOW_UNENFORCED_LIMITS"

// NewSandboxRunnerAdapter 构造沙箱 runner 适配器。
func NewSandboxRunnerAdapter(logger zerolog.Logger) *SandboxRunnerAdapter {
	opts := []runner.Option{
		runner.WithTimeout(30 * time.Second),
		runner.WithLimits(runner.Limits{
			MemoryBytes: 1 << 30, // 1 GiB
			CPUSeconds:  25,
			OpenFiles:   256,
		}),
	}

	if os.Getenv(envAllowUnenforcedSandboxLimits) != "" {
		logger.Warn().
			Str("env", envAllowUnenforcedSandboxLimits).
			Msg("sandbox resource limits will NOT be enforced on this platform; " +
				"unset this variable outside local development")
		opts = append(opts,
			runner.WithAllowUnenforcedLimits(),
			runner.WithOnUnenforcedLimits(func(argv []string, unenforced runner.Limits) {
				logger.Warn().
					Strs("argv", argv).
					Str("unenforced", unenforced.Describe()).
					Msg("sandbox build ran with some resource limits NOT enforced")
			}),
		)
	}

	return &SandboxRunnerAdapter{r: runner.New(opts...)}
}

// Run 实现 copilot.BuildExecutor。env 非 nil 时显式交给 runner（C2：wasm
// ABI 预检需要 GOOS/GOARCH/GOCACHE），nil 则继承父进程环境。
func (a *SandboxRunnerAdapter) Run(ctx context.Context, name string, args []string, workingDir string, env []string) (*bytes.Buffer, *bytes.Buffer, error) {
	return a.r.Run(ctx, name, args, runner.Options{Dir: workingDir, Env: env})
}

// IsTimeout 实现 strategy.BuildExecutor。
func (a *SandboxRunnerAdapter) IsTimeout(err error) bool {
	return errors.Is(err, runner.ErrTimeout)
}

// BuildCopilot 构造 Copilot service（S7-P1-2, ODR-043）：LLM client、
// code checker、build executor 全部在装配根注入。
//
// QT-17 S3-c-3 起本函数不再持有引擎；QT-32-A 起也不再持有回测 runner ——
// AI 产物要先进资产服务、过 promote 人工闸门才可能进回测，本仓没有
// 可核验的产物坐标时就只能拦（见 pkg/copilot 的闸门段）。这里改为注入
// 留痕落点：记不下一次生成，就不开始一次生成。
// QT-32-B 起多注入一个资产登记端口：编译通过后由它拿回真坐标；它同样是
// fail-closed 的（nil → 编译通过也不放过）。
func BuildCopilot(v *viper.Viper, chain copilot.ChainSink, assets copilot.AssetRegistrar, aiStore *aistore.Store, logger zerolog.Logger) *copilot.CopilotService {
	// 生产镜像（alpine）没有 Go 工具链：本地 runner 只在 CI / 开发机可用。
	// 配了 sandbox URL 就把 build 腿派发到独立构建容器（无出网 / 只读根 /
	// 非 root，与 ai-service 共享作业卷）；没配则保持原行为（本地 runner），
	// 但生产里 working_dir 为空仍会在 copilot 里 fail-closed。
	var executor copilot.BuildExecutor = NewSandboxRunnerAdapter(logger)
	if sandboxURL := strings.TrimSpace(v.GetString("copilot.build_sandbox_url")); sandboxURL != "" {
		executor = copilot.NewRemoteBuildExecutor(sandboxURL)
		logger.Info().
			Str("build_sandbox", sandboxURL).
			Msg("copilot build step runs in the sandbox container")
	}

	copilotService := copilot.NewCopilotService().
		WithLLMClient(newLLMClient(aiStore)).
		WithCodeChecker(StaticCheckAdapter{}).
		WithBuildExecutor(executor).
		WithChainSink(chain).
		WithAssetRegistrar(assets).
		WithLogger(logger.With().Str("component", "copilot").Logger()).
		WithWorkingDir(v.GetString("copilot.working_dir")).
		WithWASMWorkingDir(v.GetString("copilot.wasm_working_dir"))
	logger.Info().
		Bool("ai_configured", copilotService.IsConfigured()).
		Bool("asset_registrar", assets != nil).
		Str("working_dir", copilotService.WorkingDir()).
		Msg("Copilot service initialized")
	return copilotService
}

// ── 来自 core pkg/bootstrap/tools.go（AI 拆仓阶段 2 随迁，逐字搬运）──

// dataServiceBaseURL 是 data-service 的 base URL（config/env 缺省 loopback）。
//
// 抽成一处：工具组的 data.* 与回测的指数成分解析读的是同一个服务，
// 两处各写一份默认值，改端口时必漏一处。
func dataServiceBaseURL(v *viper.Viper) string {
	if u := v.GetString("data_service.url"); u != "" {
		return u
	}
	return "http://localhost:8081"
}

// BuildToolsRegistry 构造 Tools Registry（S7-P3-3, ODR-043）并注册全部
// 内置工具组。registry 经 ToolsHandler 暴露在 /api/tools/*，让外部 agent
// 服务（如 Hermes）无需读 SPEC.md 即可发现与调用平台能力。
//
// S7-P3-4（Hermes Phase 1.7 + Phase 2.2-2.3）起 hosting 21 个工具、12 组：
//   - backtest.run          (S7-P3-3, L3 gate)
//   - factor.compute/.evaluate / validate_factor / compute_factor_ic
//   - data.ohlcv/.stocks/.fundamentals
//   - strategy.list/.get
//   - walk_forward_validate (Hermes Phase 1.3, L4 gate)
//   - list_factors / save_factor / list_strategies / save_strategy（gene pool）
//   - summarize_backtest / get_strategy_lineage / get_market_regime
//   - research.profile (EQD-P2-1) / factor.hypothesis (P2-3) / strategy_health (P2-6)
//
// Wiring notes:
//   - BacktestTool 复用与 AI pipeline 相同的 contracts.BacktestRunner（零重复）。
//   - FactorTool 走 HTTP 指向 factorAPIURL —— 拆出 ai-service 后该 URL 指向
//     analysis-service（/api/factor/* 只在那里注册），不再「指向自身」。
//   - DataFetchTool 用共享 HTTPClient 指向 data-service URL。
//   - StrategyListTool / StrategyGetTool 走 HTTP 打 analysis-service 的
//     /api/strategies（QT-17 S3-c-2：不再读包级 strategy.DefaultRegistry）。
//   - Gene Pool tools 收窄接口，由 *gene_pool.FactorPool / StrategyPool 满足。
//   - ResearchProfileTool 收 *aistore.Store（QT-17 ② 自有 store）+ equitydeep.vault_path。
func BuildToolsRegistry(
	v *viper.Viper,
	factorAPIURL string,
	runner contracts.BacktestRunner,
	wfRunner builtin.WalkForwardRunner,
	factorPool builtin.FactorPoolClient,
	strategyPool builtin.StrategyPoolClient,
	researchProfile builtin.ResearchProfileClient,
	aiStore *aistore.Store,
	netGuard *tools.NetworkGuard,
	logger zerolog.Logger,
) *tools.Registry {
	reg := tools.NewRegistry()

	// 工具侧出网一律挂闸门（ADR-0004）：工具自己声明能连哪里，声明外/未声明
	// 在连接前拒。流水线/explore 用另外一套不带闸门的 client —— 那里没有
	// 「哪个工具」可言，挂上去只会把整轮探索打哑。
	var toolTransport http.RoundTripper
	if netGuard != nil {
		toolTransport = netGuard
	}

	// ── Group 1: Backtest (S7-P3-3) ──────────────────────────────────
	// 回测也是一次实验：接上 store 后每次调用都落 ai.experiments 行，
	// 累计实验计数（/api/pipeline/experiments/count）由这些行派生。
	backtestTool := builtin.NewBacktestTool(runner)
	if aiStore != nil {
		backtestTool = backtestTool.WithExperimentRecorder(aiStore)
	}
	if err := reg.Register(backtestTool); err != nil {
		logger.Fatal().Err(err).Msg("failed to register backtest.run tool")
	}

	// ── Group 2: Factor — HTTP + expression-based (S7-P3-3 + Hermes 1.1/1.2) ─
	factorClient := client.NewFactorClient(factorAPIURL, client.WithTransport(toolTransport))
	if err := reg.Register(builtin.NewFactorComputeTool(factorClient)); err != nil {
		logger.Fatal().Err(err).Msg("failed to register factor.compute tool")
	}
	if err := reg.Register(builtin.NewFactorEvaluateTool(factorClient)); err != nil {
		logger.Fatal().Err(err).Msg("failed to register factor.evaluate tool")
	}
	// Hermes Phase 1.1: L1 syntax gate — delegates Parse + operator/field
	// gate to core's POST /api/expression/validate (QT-17 S3-c-4：本仓不再
	// import tellurion/pkg/expression).
	expressionClient := client.NewExpressionClient(factorAPIURL,
		client.WithTokenFromContext(), client.WithInsecureLoopback(),
		client.WithTransport(toolTransport))
	if err := reg.Register(builtin.NewValidateFactorTool(expressionClient)); err != nil {
		logger.Fatal().Err(err).Msg("failed to register validate_factor tool")
	}
	// Hermes Phase 1.2: L2 quick IC gate — reuses the same factor HTTP client.
	if err := reg.Register(builtin.NewComputeFactorICTool(factorClient)); err != nil {
		logger.Fatal().Err(err).Msg("failed to register compute_factor_ic tool")
	}

	// ── Group 3: Data fetch (S7-P3-3) ───────────────────────────────
	// 与 main.go 的 DataSourceClient 用同一份凭证（data_service.token）：
	// data 读面在真鉴权栈下要求 service|viewer|trader|admin 之一。
	//
	// 出网闸门（V-39.P3/P6）：data 三工具是只读 MCP 面里直接发 HTTP 的工具组，
	// 它们的 client 必须挂在 tools.NetworkGuard 上——工具声明什么就只能连什么；
	// 未声明 / 声明外 / 没有 permit 都在连接前被拒，并由审计闸门留痕。
	// main.go 的 dataClient（成分股别名、交易日历）不挂闸门：那两条不是工具
	// 调用，没有「哪个工具」可言，闸门在那里没有判定依据。
	dataHTTPClient := outboundHTTPClient
	if netGuard != nil {
		dataHTTPClient = netGuard.HTTPClient(outboundHTTPClient.Timeout)
	}
	dataClient := builtin.NewDataSourceClient(
		dataServiceBaseURL(v), dataHTTPClient,
		builtin.WithServiceToken(v.GetString("data_service.token")))
	if err := reg.Register(builtin.NewDataOHLCVTool(dataClient)); err != nil {
		logger.Fatal().Err(err).Msg("failed to register data.ohlcv tool")
	}
	if err := reg.Register(builtin.NewDataStocksTool(dataClient)); err != nil {
		logger.Fatal().Err(err).Msg("failed to register data.stocks tool")
	}
	if err := reg.Register(builtin.NewDataFundamentalsTool(dataClient)); err != nil {
		logger.Fatal().Err(err).Msg("failed to register data.fundamentals tool")
	}

	// ── Group 4: Strategy catalog (S7-P3-3, QT-17 S3-c-2) ────────────
	// strategy.list / strategy.get 改走 core 的 `GET /api/strategies`
	// （默认分支合并「注册表 ∪ DB 活跃项」），本仓不再读包级注册表、
	// 不再 import tellurion/pkg/strategy。base URL 与因子工具同源。
	strategyClient := client.NewStrategyClient(factorAPIURL, client.WithTransport(toolTransport))
	if err := reg.Register(builtin.NewStrategyListTool(strategyClient)); err != nil {
		logger.Fatal().Err(err).Msg("failed to register strategy.list tool")
	}
	if err := reg.Register(builtin.NewStrategyGetTool(strategyClient)); err != nil {
		logger.Fatal().Err(err).Msg("failed to register strategy.get tool")
	}

	// ── Group 5: Walk-forward validation (Hermes Phase 1.3, L4 gate) ─
	// 走查同样要记一行实验（失败也记），否则 Hermes 直调工具的试错不可见。
	wfTool := builtin.NewWalkForwardValidateTool(wfRunner)
	if aiStore != nil {
		wfTool = wfTool.WithExperimentRecorder(aiStore)
	}
	if err := reg.Register(wfTool); err != nil {
		logger.Fatal().Err(err).Msg("failed to register walk_forward_validate tool")
	}

	// ── Group 6: Gene Pool — factor + strategy CRUD (Hermes Phase 1.4/1.5) ─
	if err := reg.Register(builtin.NewListFactorsTool(factorPool)); err != nil {
		logger.Fatal().Err(err).Msg("failed to register list_factors tool")
	}
	if err := reg.Register(builtin.NewSaveFactorTool(factorPool)); err != nil {
		logger.Fatal().Err(err).Msg("failed to register save_factor tool")
	}
	if err := reg.Register(builtin.NewListStrategiesTool(strategyPool)); err != nil {
		logger.Fatal().Err(err).Msg("failed to register list_strategies tool")
	}
	if err := reg.Register(builtin.NewSaveStrategyTool(strategyPool)); err != nil {
		logger.Fatal().Err(err).Msg("failed to register save_strategy tool")
	}

	// ── Group 7: Summarization (Hermes Phase 1.6) ───────────────────
	if err := reg.Register(builtin.NewSummarizeBacktestTool()); err != nil {
		logger.Fatal().Err(err).Msg("failed to register summarize_backtest tool")
	}

	// ── Group 8: Lineage (Hermes Phase 2.2, gene pool lineage) ─────
	if err := reg.Register(builtin.NewGetStrategyLineageTool(strategyPool)); err != nil {
		logger.Fatal().Err(err).Msg("failed to register get_strategy_lineage tool")
	}

	// ── Group 9: Market regime (Hermes Phase 2.3) ──────────────────
	// QT-17 S3-c-1：regime 判定改走 core 的一次粗粒度 HTTP 调用
	// （POST /api/risk/detect_regime 的 symbol + 日期区间形状），本仓不再
	// 持有 risk.RiskManager、不再自己取 OHLCV 算指标。base URL 与因子工具
	// 同源（analysis-service）。
	if err := reg.Register(builtin.NewGetMarketRegimeTool(
		client.NewRiskClient(factorAPIURL, client.WithTransport(toolTransport)))); err != nil {
		logger.Fatal().Err(err).Msg("failed to register get_market_regime tool")
	}

	// ── Group 10: Research profile (EQD-P2-1, bridge B2) ───────────
	// Reads the EquityDeep research archive, preferring the research.*
	// projection and falling back to the contract C2 mirror under
	// equitydeep.vault_path (env EQUITYDEEP_VAULT_PATH). The vault is
	// mounted read-only; an empty path simply disables the fallback.
	if err := reg.Register(builtin.NewResearchProfileTool(researchProfile, v.GetString("equitydeep.vault_path"))); err != nil {
		logger.Fatal().Err(err).Msg("failed to register research.profile tool")
	}

	// ── Group 11: Factor hypothesis (P2-3) ─────────────────────────
	// 「这个因子凭什么有效」—— 采用一个因子之前先看它的机制来自哪里。
	//
	// 显式判空而不是直接传 aiStore：具体指针类型（*aistore.Store）
	// 的 nil 塞进接口会变成非 nil 的接口值，工具会拿着空指针去查库
	//（P1-1b 的老坑）。没连库时工具仍可用 —— 它回退到 domain 里的内置假设表。
	var hs builtin.FactorHypothesisStore
	if aiStore != nil {
		hs = aiStore
	}
	if err := reg.Register(builtin.NewFactorHypothesisTool(hs)); err != nil {
		logger.Fatal().Err(err).Msg("failed to register factor.hypothesis tool")
	}

	// ── Group 12: Strategy health (P2-6) ───────────────────────────
	// 「这个策略是不是开始不行了」—— 滚动指标 + 概念漂移检测。
	// 接上之前 pkg/ai/drift 与 pkg/strategy/monitor 是两个零调用方的孤儿包，
	// 实现完整却没人消费。无状态：每次调用新建 monitor 喂完整段序列。
	if err := reg.Register(builtin.NewStrategyHealthTool()); err != nil {
		logger.Fatal().Err(err).Msg("failed to register monitor.strategy_health tool")
	}

	logger.Info().
		Int("tool_count", len(reg.List())).
		Msg("Tools Registry initialized (S7-P3-3 + Hermes Phase 1.7 + Phase 2.2-2.3 + EQD-P2-1): 21 tools exposed at /api/tools/* — backtest/factor/data/strategy/gene-pool/walk-forward/summarize/lineage/regime/research/hypothesis/health")
	return reg
}

// FactorAPIURL 从 server.port 推导 analysis 侧 factor 端点基址
// （analysis 自指；ai-service 则显式传 analysis 的地址）。
func FactorAPIURL(v *viper.Viper, defaultPort int) string {
	if port := v.GetInt("server.port"); port != 0 {
		return fmt.Sprintf("http://localhost:%d", port)
	}
	return fmt.Sprintf("http://localhost:%d", defaultPort)
}
