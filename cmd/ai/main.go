package main

// ai-service（cmd/ai）—— AI 实验员侧的进程边界（ADR-027 §5 第 8 步的
// 前置切片，AI 拆仓阶段 1）。
//
// 职责：承载 Copilot / pipeline / explore / tools 四族 handler 与 Tools
// Registry 的装配，让「试什么」（AI 领域）住进自己的进程；analysis-service
// 对这四族路由做纯反代（cmd/analysis/handlers_ai_proxy.go），前端与
// openapi 契约零改动。
//
// 依赖方向（拆仓后的不变量，repoguard/ai_boundary 盯）：QT-17 S3-d 起本进程
// 对 core **零编译依赖**（bootstrap / observability 已换 kit 或本仓自持），
// 只经 HTTP 调 analysis-service；core 侧对 pkg/ai 的引用早在阶段 2 归零。
//
// QT-17 S3-c-3 起本进程**不再装配回测引擎**：回测 / walk-forward / 表达式
// 校验都走 core analysis-service 的 HTTP 粗粒度端点，"回测行为对等"由
// 「同一个 core 进程执行」直接保证，而不是靠两份引擎装配逐项对齐。

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	kitauth "github.com/ruoxizhnya/tellurion-kit/auth"
	kitdb "github.com/ruoxizhnya/tellurion-kit/db"
	kithttpserver "github.com/ruoxizhnya/tellurion-kit/httpserver"
	kitlogging "github.com/ruoxizhnya/tellurion-kit/logging"
	kitobservability "github.com/ruoxizhnya/tellurion-kit/observability"
	"github.com/spf13/viper"
	"tellurion-agent/pkg/ai"
	"tellurion-agent/pkg/ai/client"
	"tellurion-agent/pkg/ai/gene_pool"
	"tellurion-agent/pkg/ai/pipeline"
	"tellurion-agent/pkg/ai/tools"
	"tellurion-agent/pkg/ai/tools/builtin"
	"tellurion-agent/pkg/aistore"
)

func main() {
	// S3-d：配置 / 日志 / 指标 / 生命周期全部本仓自持（core bootstrap 退场）。
	preLogger := zerolog.New(os.Stdout).With().Timestamp().Logger()
	v, err := loadConfig("config/ai-service.yaml")
	if err != nil {
		preLogger.Fatal().Err(err).Msg("Failed to read config file")
	}
	logger := kitlogging.New(v.GetString("logging.level"), v.GetString("logging.format"), os.Stdout)
	m := initMetrics(logger)

	// 出站地址启动期体检：宿主机上若还留着容器 DNS（data-service 等），
	// 在这里点名该注入的 env 并退出，而不是等第一次工具调用远处报错。
	validateOutboundEndpoints(v, logger)

	// QT-17 ②：实验/研究/假设域的自有 store（ai schema，幂等迁移 + 内置
	// 假设种子）。DSN 与 core store 同源同键（database.*），只是落自己的表；
	// 连接能力用 kit（D10），不借 core 的 storage.BuildDSN。
	aiDSN, err := kitdb.BuildDSN(kitdb.Config{
		URL:      v.GetString("database.url"),
		Host:     v.GetString("database.host"),
		Port:     v.GetInt("database.port"),
		User:     v.GetString("database.user"),
		Password: v.GetString("database.password"),
		Name:     v.GetString("database.database"),
		SSLMode:  v.GetString("database.sslmode"),
	})
	if err != nil {
		logger.Fatal().Err(err).Msg("invalid ai store database configuration")
	}
	aiStore, err := aistore.NewStore(context.Background(), aiDSN, kitdb.DefaultPoolOptions())
	if err != nil {
		logger.Fatal().Err(err).Msg("Failed to initialize ai store")
	}
	defer aiStore.Close()

	// AGENT-EXPLORE-STATE-REAP：启动期收尸。explore 的运行态是进程内 map
	// （D10=b：接受易失），但每次尝试的 running 行落在 ai.experiments 里；
	// 进程崩溃后没有任何存活者会收尾它们。把本进程启动前就已存在的 running
	// 行标成 failed/orphan，观察面才不会永远显示「正在跑」。
	reapExploreLeavings(context.Background(), aiStore, time.Now(), logger)

	// QT-17 S3-b：本进程只消费 token claims（kit/auth 解析 + 本仓角色常量），
	// 不再经 bootstrap.InitAuth 借 core 连接池读 users 表。用户库留在 core。
	authSvc, authMode := initTokenService(v, logger)

	// ── 回测 / walk-forward 只走 HTTP（QT-17 S3-c-3）───────────────
	//
	// 本进程不再装配 backtest.Engine / WalkForwardEngine：逐 bar 执行留 core，
	// agent 一次请求覆盖整段区间（D24 粗粒度动作）。凭据三级优先：
	//   1) 入站请求的 Authorization（网关转发，审计落到真人）；
	//   2) core_service.token —— 服务间 service token（容器内 explore / 后台
	//      作业无人值守时的合法通路，core route policy 的 Service 档）；
	//   3) loopback 开发模式（只对 loopback 地址生效）。
	// 三者都没有时 fail-closed，不降级成匿名调用。
	analysisURL := analysisAPIURL(v)
	coreToken := strings.TrimSpace(v.GetString("core_service.token"))
	btClient := client.NewBacktestClient(
		analysisURL,
		client.WithTokenFromContext(),
		client.WithServiceToken(coreToken),
		client.WithInsecureLoopback(),
	)
	if coreToken == "" {
		logger.Warn().
			Msg("core_service.token is empty: unattended calls to core (explore / background jobs) will fail closed unless an inbound JWT is forwarded or the target is loopback; set CORE_SERVICE_TOKEN")
	}
	// universe 里的指数别名（csi300 等）在这里换成显式成分股：core 的
	// index_code 展开已随数据面退役，本进程是唯一的回测出网点，别名解析
	// 也只该落在这里（读面是 data-service 的 /index/{code}/constituents）。
	//
	// 读 data 也要凭证：data-service 的读面要求 service|viewer|trader|admin
	// 之一，无人干预时没有入站 JWT 可转发，只能用自己的服务身份。
	dataToken := strings.TrimSpace(v.GetString("data_service.token"))
	dataClient := builtin.NewDataSourceClient(
		dataServiceBaseURL(v), outboundHTTPClient, builtin.WithServiceToken(dataToken))
	if dataToken == "" {
		logger.Warn().
			Msg("data_service.token is empty: index-constituent / trading-calendar reads will 401 on a stack with JWT_SECRET; set DATA_SERVICE_TOKEN")
	}
	poolResolver := NewStockPoolResolver(dataClient)
	// 部署默认本金（协议轮次由 ctx 里的冻结值覆盖；未设置 ⇒ 1e6）。
	runnerOpts := []RunnerOption{WithDefaultInitialCapital(v.GetFloat64("backtest.initial_capital"))}
	backtestRunner := NewHTTPBacktestRunner(btClient, poolResolver, runnerOpts...)
	wfRunner := NewHTTPWalkForwardRunner(btClient, runnerOpts...)

	// 工具出网闸门（ADR-0004）：工具侧 client 挂闸门（默认拒绝、声明外拒绝、
	// 拒绝留痕），流水线/explore 继续用不带闸门的实例 —— 同一个 core 端点，
	// 两种调用面，按**实例**分开而不是按调用点临时切换。
	var netGuard *tools.NetworkGuard
	if aiStore != nil {
		gate, gateErr := ai.NewAuditGate(aiStore, nil)
		if gateErr != nil {
			logger.Fatal().Err(gateErr).Msg("failed to build mcp audit gate for tools")
		}
		netGuard = tools.NewNetworkGuard(outboundHTTPClient.Transport, gate)
	}
	toolBacktestRunner := backtestRunner
	toolWfRunner := wfRunner
	if netGuard != nil {
		toolBtClient := btClient.CloneWithTransport(netGuard)
		toolBacktestRunner = NewHTTPBacktestRunner(toolBtClient, poolResolver, runnerOpts...)
		toolWfRunner = NewHTTPWalkForwardRunner(toolBtClient, runnerOpts...)
	}
	// explore 的 lookback 搜索上界要按窗口可用 bar 数派生（EXPLORE-LOOKBACK-BAR-BOUND）：
	// bar 数取自 data 的交易日历，与成分股读取同一个 DataSourceClient（同一份凭证）。
	windowBars := newCalendarWindowBars(dataClient)

	// V3.0 M0-01：协议化研究读面。空 URL = 未装配 —— legacy 探索照旧，
	// 带 protocol_ref 的请求 503（没有协议账不按请求值裸跑）。
	// 凭证与 core 同样的三级链：入站 JWT > research_service.token > 无（fail-closed）；
	// 与 BacktestClient 不同，research 没有 loopback 匿名例外。
	var researchSrc researchSource
	researchURL := strings.TrimRight(v.GetString("research_service.url"), "/")
	researchToken := strings.TrimSpace(v.GetString("research_service.token"))
	if researchURL != "" {
		researchSrc = client.NewResearchClient(
			researchURL,
			dataServiceBaseURL(v),
			dataToken,
			client.WithTokenFromContext(),
			client.WithServiceToken(researchToken),
		)
		if researchToken == "" {
			logger.Warn().Msg("research_service.token is empty: protocol_ref explore requires an inbound JWT or RESEARCH_SERVICE_TOKEN; otherwise 401 (fail-closed)")
		}
	} else {
		logger.Warn().Msg("research_service.url is empty: protocol_ref explore requests will 503 (legacy/unfrozen requests unaffected)")
	}

	copilotService := BuildCopilot(v, NewChainSink(aiStore), NewStrategyAssetRegistrar(v, logger), aiStore, logger)

	factorPool := gene_pool.NewFactorPool(aiStore.Pool())
	strategyPool := gene_pool.NewStrategyPool(aiStore.Pool())

	// factor.compute / factor.evaluate / compute_factor_ic 在当前栈上**不可用**：
	// core 只注册 POST /api/factor/registrations 与反代 GET /api/factors/:name，
	// 从来没有 /api/factor/compute|evaluate（ADR-041）。三个工具会显式返回
	// 「该能力当前未提供」，不发起 HTTP 请求；analysisURL 仍保留以便将来重新接线。
	toolsRegistry := BuildToolsRegistry(
		v,
		analysisURL,
		toolBacktestRunner,
		toolWfRunner,
		factorPool,
		strategyPool,
		aiStore,
		aiStore,
		netGuard,
		logger,
	)

	applyGinMode(v, logger)
	router := buildRouter(authSvc, authMode, v, logger)

	// 健康探针（local-stack netstat 断言 + compose healthcheck 消费）。
	// 规范名 /healthz（X-PROBE-CANONICAL-HEALTHZ）；/health 是兼容别名，
	// 保留一个周期，删除别名时另立单。
	registerHealthProbes(router)
	// 就绪探针：/healthz 只看进程活着，/readyz 还要看「库能连 + ai.* 启动迁移
	// 到位」。库断开时这里 503、/healthz 仍 200 —— 编排器摘流量但不重启进程。
	registerReadiness(router, aiStore, logger)
	router.GET("/metrics", kitobservability.Handler(m))

	// ── 四族 AI 路由（自 analysis 迁入，路径不变）────────────────────
	registerCopilotRoutes(router, copilotService)

	// P1-1b：实验日志落点。QT-17 ④ 已**停写** legacy public.experiments，
	// 写路径只剩本仓自持的 ai.experiments —— aistore.Store 同时满足
	// pipeline.ExperimentSink 与 explore 的 verdictSink，不再需要双写适配器。
	// 显式判空而非直接传 —— 具体指针的 nil 塞进接口会变成非 nil 接口值
	// （P0-5 同款坑）。
	var expSink pipeline.ExperimentSink
	if aiStore != nil {
		expSink = aiStore
	}
	registerPipelineRoutes(router, backtestRunner, expSink)
	registerExploreRoutes(router, backtestRunner, expSink, windowBars, researchSrc)

	// AUD-02 (ODR-065 H5)：WithToolsAuth 按工具的审计副作用类做 per-tool
	// RBAC —— save_factor / save_strategy 要 trader-or-admin，其余未分类
	// 一律 admin（fail-closed）。
	NewToolsHandler(toolsRegistry, logger, WithToolsAuth(authSvc, authMode)).RegisterRoutes(router)

	srv := startHTTPServer(router, v, logger, "AI Service (ai-service)")

	sig := waitForShutdown()
	logger.Info().Str("signal", sig.String()).Msg("Shutdown signal received; beginning graceful drain")
	// 本进程不持有 core 的 job service / alert manager / store：
	// gracefulShutdown 只负责 HTTP 优雅退出，aiStore 由 defer 自行收尾。
	gracefulShutdown(srv, logger)
}

// registerHealthProbes 注册存活探针：/healthz 为规范名
// （X-PROBE-CANONICAL-HEALTHZ，2026-11-13），/health 为兼容别名，两者同
// handler、同响应体。别名保留一个周期，删除时另立单（不在本函数里悄悄删）。
func registerHealthProbes(router *gin.Engine) {
	healthz := func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"service": "ai-service",
			"status":  "ok",
		})
	}
	router.GET("/healthz", healthz)
	router.GET("/health", healthz)
}

// analysisAPIURL 解析 core analysis-service 的基址
// （ai_service.factor_api_url，缺省 :8085）。因子工具与 QT-67 的
// 日历/上市窗口只读动作共用同一个服务；配置键名是历史沿用，不再只指因子。
func analysisAPIURL(v *viper.Viper) string {
	if u := v.GetString("ai_service.factor_api_url"); u != "" {
		return u
	}
	return "http://localhost:8085"
}

// aiPublicPaths 是免鉴权路径。与 core 的 auth.PublicPaths() 基本一致：
// 本进程并不注册 /api/auth/* 这些路由，但反代/探针可能把请求打到这里，
// 401 与 404 的区别会影响前端的鉴权姿势判断，故保持同一张表。
//
// **不收 core 的 `/api/health`**：本进程只注册 `/healthz`（存活，规范名）、
// `/health`（兼容别名）与 `/readyz`、`/api/readyz`（就绪），没有 `/api/health`。
// 多留一条不存在的路径，只会让误打过来的探针把 404 当成「路由在、但服务异常」，
// 把配置错误藏起来（X-LOW-CLEANUP，2026-11-12）。
var aiPublicPaths = []string{
	"/api/auth/login",
	"/api/auth/refresh",
	"/api/auth/status",
	"/api/auth/bootstrap",
	"/healthz",
	"/health",
	"/readyz",
	"/api/readyz",
	"/metrics",
}

// initTokenService 构造 kit 的 token 服务，并执行本仓的启动门
// （`decideAuthStartup`：三态裁决，非回环绑定 + 无 secret + 无声明直接拒绝启动）。
//
// 与旧 `bootstrap.InitAuth` 的差别（S3-b 有意为之）：不持有连接池、不读写
// users、不写 audit_logs —— 本进程只验证 token 签名与 claims。
func initTokenService(v *viper.Viper, logger zerolog.Logger) (*kitauth.TokenService, authMode) {
	d := decideAuthStartup(
		v.GetString("auth.jwt_secret"),
		v.GetBool("auth.allow_insecure"),
		v.GetString("server.host"),
		v.GetString("auth.insecure_exposure"),
	)
	if d.Refuse {
		logger.Fatal().Msg(d.Reason)
	}

	svc := kitauth.NewTokenService(kitauth.Config{
		JWTSecret:       d.Secret,
		AccessTokenTTL:  v.GetDuration("auth.access_token_ttl"),
		RefreshTokenTTL: v.GetDuration("auth.refresh_token_ttl"),
		Issuer:          v.GetString("auth.issuer"),
		PublicPaths:     aiPublicPaths,
	})
	switch d.Mode {
	case authModeEnforced:
		logger.Info().
			Int("access_ttl_sec", int(svc.AccessTTL().Seconds())).
			Msg("auth: JWT enabled (token claims only; users live in core)")
	case authModeUnavailable:
		logger.Warn().
			Msg("auth: JWT secret missing — reads stay public; write endpoints and tool " +
				"execution return 503 auth_unavailable. Set JWT_SECRET to enable them")
	case authModeOpen:
		logger.Warn().Msg(openAccessWarning(v.GetString("server.host"), v.GetInt("server.port")))
	}
	return svc, d.Mode
}

// openAccessWarning 生成第 3 态（显式放开）的启动 WARN 文本。
//
// 必须同时说出「写面无鉴权」与**实际绑定地址**（`server.host:server.port`，
// 直接插值，不猜）；非回环绑定（含空 host = 监听全部接口）追加「已对外暴露」，
// 回环绑定只写地址。exposure 声明只标明是**声明**，不代表运行期保证 ——
// 容器绑 0.0.0.0 时再说「loopback only」是错的，会误导审计。
func openAccessWarning(host string, port int) string {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	head := "auth: INSECURE open-access mode — 写面无鉴权"
	bind := fmt.Sprintf("bind address %q is loopback", addr)
	if !isLoopbackHost(host) {
		head = "auth: INSECURE open-access mode — 写面无鉴权 且已对外暴露"
		bind = fmt.Sprintf("bind address %q is non-loopback and 已对外暴露", addr)
	}
	return head + "：write endpoints and tool execution accept unauthenticated requests; " +
		bind + "; AUTH_INSECURE_EXPOSURE=loopback-published is a declaration of the " +
		"publish layer, not a runtime guarantee"
}

// buildRouter 组装 HTTP 中间件链：recovery、CORS、限流、请求日志、鉴权。
//
// 为什么本仓自持而不是继续用 `bootstrap.BuildRouter`：后者形参是 core 的
// `*auth.Service`（带连接池、audit 写库）。S3-d 起路由生命周期与限流/回环门
// 全部由本仓持有，kit 只提供 CORS 与错误响应。
func buildRouter(authSvc *kitauth.TokenService, mode authMode, v *viper.Viper, logger zerolog.Logger) *gin.Engine {
	router := gin.New()
	router.Use(gin.Recovery())
	router.Use(kithttpserver.CORS(kithttpserver.AllowedOrigins(v)))
	router.Use(newRateLimiter(rateLimitPerMinute(v), time.Minute).Middleware())
	router.Use(requestLogger(logger))
	switch mode {
	case authModeEnforced:
		router.Use(authSvc.Middleware())
		// 回测 / walk-forward / 表达式校验要打 core 的变更端点；以调用者
		// 本人身份转发（本进程不签发 token）。显式放进请求 ctx，异步链路
		// 由调用方用 context.WithoutCancel 保留值。
		router.Use(forwardBearerToken())
	case authModeOpen:
		// 明确放开的形态：逐请求回环来源门只在绑定回环时生效；容器绑
		// 0.0.0.0 的暴露面由 AUTH_INSECURE_EXPOSURE=loopback-published 的
		// 发布层声明 + 部署静态护栏保证（ADR-025）。
		if isLoopbackHost(v.GetString("server.host")) {
			router.Use(loopbackOnly())
		}
	default: // authModeUnavailable
		// 无 secret 且未声明放开：读面公开，写面与工具执行 503。
		router.Use(writeSurfaceUnavailable())
	}
	return router
}

// forwardBearerToken 把入站 `Authorization: Bearer <jwt>` 放进请求 ctx，
// 供 client.BacktestClient（WithTokenFromContext）转发给 core。
//
// 只放值、不做鉴权判断：鉴权已由 authSvc.Middleware 完成；这里缺失 token
// 也不拒绝请求（工具/只读路径可能根本不打 core），真正需要凭证的调用会在
// 客户端 fail-closed。
func forwardBearerToken() gin.HandlerFunc {
	return func(c *gin.Context) {
		token := bearerTokenFromHeader(c.GetHeader("Authorization"))
		if token != "" {
			c.Request = c.Request.WithContext(
				client.WithBearerTokenInContext(c.Request.Context(), token))
		}
		c.Next()
	}
}
