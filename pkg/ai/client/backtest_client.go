package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"tellurion-agent/pkg/ai/diag"
)

// ErrBacktestFailed 标记「core 判本次 run 失败」这一**语义**失败，与传输层错误区分开：
// 前者重试同一个请求不会变好（参数 / 数据 / 契约问题），后者才可能是瞬时的。
// 判据用 errors.Is(err, ErrBacktestFailed)，不要去比错误文案。
var ErrBacktestFailed = errors.New("backtest failed")

// authSettings 是与 core 通信时的凭证设置（QT-17 S3-c-4 起被多个客户端共用：
// BacktestClient / ExpressionClient 都要以入站调用者身份打 analysis-service）。
type authSettings struct {
	bearerToken           string
	serviceToken          string
	tokenFromContext      bool
	allowInsecureLoopback bool
	// transport 是装配方注入的 HTTP transport（出网闸门，见 ADR-0004）。
	// nil = 用标准库默认 transport。它不是凭证，只是与凭证一样在构造期
	// 固定、运行期不改。
	transport http.RoundTripper
}

// authorize 给请求挂上凭证；无凭证且未显式允许 loopback 开发时**不发请求**。
//
// 优先级：静态用户 token（WithBearerToken）> 入站请求 token（WithTokenFromContext）
// > 服务间 token（WithServiceToken）> loopback 开发模式。
// 服务间 token 排在入站 token 之后：有人在调用时就用那个人的身份，
// 无人值守（容器内 explore、后台作业）才退回服务自己的身份。
func (a *authSettings) authorize(req *http.Request, baseURL string) error {
	token := a.bearerToken
	if token == "" && a.tokenFromContext {
		token = BearerTokenFromContext(req.Context())
	}
	if token == "" {
		token = a.serviceToken
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		return nil
	}
	if a.allowInsecureLoopback {
		if isLoopbackURL(baseURL) {
			return nil
		}
		return fmt.Errorf("WithInsecureLoopback 只允许 loopback 地址：baseURL %q 不是 loopback，拒绝无凭证调用；服务间调用请配 WithServiceToken", baseURL)
	}
	return fmt.Errorf("对 core 的请求没有凭证（默认 fail-closed）：用 WithBearerToken 配 JWT；服务间调用用 WithServiceToken；本地 loopback 开发用 WithInsecureLoopback 显式开启")
}

// BacktestClient is an HTTP client for the backtest API
type BacktestClient struct {
	baseURL    string
	httpClient *http.Client
	auth       authSettings
}

// bearerTokenContextKey 是本包在 context 里携带「入站请求的 JWT」的键。
//
// QT-17 S3-c-3：回测从进程内改为 HTTP 后，agent 需要以**调用者本人**的身份
// 打 core（POST /api/backtest 至少 trader）。token 由 HTTP handler 从入站
// 请求取出放进 ctx，客户端只负责转发 —— 不签发、不刷新、不落盘。
type bearerTokenContextKey struct{}

// WithBearerTokenInContext 把入站请求的 JWT 放进 ctx，供 BacktestClient
// （WithTokenFromContext）在发出请求时转发。
//
// 异步链路（copilot 的 goroutine、explore 的循环）必须显式把值带过去：
// context.Background() 会丢掉它，客户端随即 fail-closed，而不是静默降级成
// 匿名调用。
func WithBearerTokenInContext(ctx context.Context, token string) context.Context {
	token = strings.TrimSpace(token)
	if token == "" {
		return ctx
	}
	return context.WithValue(ctx, bearerTokenContextKey{}, token)
}

// initialCapitalContextKey 是本包在 context 里携带「本次运行的本金」的键。
//
// 为什么走 ctx 而不是请求参数：core 自 AD-3（CONTRACTS-REQ-02）起把
// `initial_capital` 变成**必填**（未填与显式 0 都 400，不再默认 1e6），
// 而本金是「这一轮按什么口径跑」的运行级输入 —— 协议轮次取协议冻结值，
// legacy 轮次取部署默认。runner 是全进程共用的一个实例，按轮次覆盖只能走
// ctx（与入站 JWT 同一套做法）；调用方不写就由 runner 的部署默认兜底。
type initialCapitalContextKey struct{}

// WithInitialCapitalInContext 声明本次运行的初始资金（必须为正有限值）。
//
// 非正数直接忽略：ctx 里放一个 0 会让 core 400，而「没声明」与「声明了 0」
// 在这里必须可分 —— 前者走部署默认，后者是调用方的错，不该被静默改写成默认。
func WithInitialCapitalInContext(ctx context.Context, capital float64) context.Context {
	if !(capital > 0) || math.IsInf(capital, 0) || math.IsNaN(capital) {
		return ctx
	}
	return context.WithValue(ctx, initialCapitalContextKey{}, capital)
}

// InitialCapitalFromContext 读出 ctx 里声明的本金；第二个返回值表示「有没有声明」。
func InitialCapitalFromContext(ctx context.Context) (float64, bool) {
	if ctx == nil {
		return 0, false
	}
	v, ok := ctx.Value(initialCapitalContextKey{}).(float64)
	if !ok || !(v > 0) {
		return 0, false
	}
	return v, true
}

// lockedParamsContextKey 是本包在 context 里携带「本次运行的锁定口径」的键。
//
// 为什么需要它：core 自 V-40.P2 起**没有 locked_params 就 400 params_unlocked**
// （三键全必填），而协议轮次的这三个值是**冻结**的（`base_run_spec.fill_timing`
// / `slippage_rate` / `commission_rate`）—— 设计口径是「协议冻结值是重放唯一
// 来源」，因此协议轮次必须把它们原样声明出去，而不是让 core 拿部署配置去顶。
//
// 与 WithInitialCapitalInContext 同一套做法（runner 全进程共用，按轮次覆盖只能
// 走 ctx），但语义不同：这里**不代填默认值** —— 没有声明就是没有锁，core 会 400，
// 那是可见的失败，不是一份自述的锁。
type lockedParamsContextKey struct{}

// WithLockedParamsInContext 声明本次运行的锁定口径（协议冻结值）。
func WithLockedParamsInContext(ctx context.Context, lp LockedParams) context.Context {
	if lp.FillTiming == "" {
		return ctx
	}
	return context.WithValue(ctx, lockedParamsContextKey{}, lp)
}

// LockedParamsFromContext 读出 ctx 里声明的锁定口径；第二个返回值表示「有没有声明」。
func LockedParamsFromContext(ctx context.Context) (LockedParams, bool) {
	if ctx == nil {
		return LockedParams{}, false
	}
	v, ok := ctx.Value(lockedParamsContextKey{}).(LockedParams)
	if !ok || v.FillTiming == "" {
		return LockedParams{}, false
	}
	return v, true
}

// BearerTokenFromContext 读出 WithBearerTokenInContext 放进来的 token。
func BearerTokenFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	token, _ := ctx.Value(bearerTokenContextKey{}).(string)
	return token
}

// Option configures a client's credential handling. Shared by every client
// that talks to core analysis-service, so `WithBearerToken` etc. apply the
// same way to BacktestClient and ExpressionClient.
type Option func(*authSettings)

// WithBearerToken 让客户端以 `Authorization: Bearer <token>` 调 core（QT-50 ④ 的
// JWT 消费面）。token 由装配方持有 / 转发，本包不签发、不刷新。
func WithBearerToken(token string) Option {
	return func(a *authSettings) { a.bearerToken = strings.TrimSpace(token) }
}

// WithInsecureLoopback 显式开启「无凭证的本地开发」模式（REV-01-A ③-2）。
// 只对 loopback 地址生效：非 loopback 的 baseURL 即使开了这个开关也会被拒绝 ——
// 「本地开发」不该变成「对远端悄悄降级成匿名调用」。
func WithInsecureLoopback() Option {
	return func(a *authSettings) { a.allowInsecureLoopback = true }
}

// WithServiceToken 让客户端在**没有入站用户 token**时以服务身份调 core。
//
// 这是容器内无人值守链路（explore / 后台作业）的合法凭证通路：token 由 core 的
// `tools/issue_service_token.go` 用共享 JWT_SECRET 签发（sub=service:agent，
// role=service），core 的 route policy 已把 `POST /api/backtest` 放进 Service 档。
// 它不是「更高角色」，也不进交易/管理面 —— 泄露不得等值于下单权。
//
// 有人调用时入站 JWT 优先（见 authorize），审计能落到真人身上。
func WithServiceToken(token string) Option {
	return func(a *authSettings) { a.serviceToken = strings.TrimSpace(token) }
}

// WithTokenFromContext 开启「按请求转发入站 JWT」（QT-17 S3-c-3）。
//
// 优先级：静态 token（WithBearerToken）> ctx 里的 token > loopback 开发模式。
// 三者都没有时仍然 fail-closed —— 不降级成匿名调用。
func WithTokenFromContext() Option {
	return func(a *authSettings) { a.tokenFromContext = true }
}

// NewBacktestClient creates a new backtest client.
//
// 默认 **fail-closed**：没有凭证（WithBearerToken）且没有显式开启 loopback 开发模式时，
// 请求在发出去之前就被拒绝，不静默降级成匿名调用。
func NewBacktestClient(baseURL string, opts ...Option) *BacktestClient {
	c := &BacktestClient{
		baseURL: baseURL,
		httpClient: &http.Client{
			// 同步回测在 core 侧的预算是 10 分钟；walk-forward 是「N 个窗口
			// 串行 × 每窗一次回测」，30 分钟是它的上界而不是目标。调用方的
			// ctx 若更早结束，会先取消（这里只是兜底，防止挂死）。
			Timeout: 30 * time.Minute,
		},
	}
	for _, opt := range opts {
		opt(&c.auth)
	}
	if c.auth.transport != nil {
		c.httpClient.Transport = c.auth.transport
	}
	return c
}

// CloneWithTransport 返回一个共享凭证配置、但出站走给定 transport 的副本。
//
// 用途：同一个 core 端点会同时服务「工具调用」与「流水线/explore」。工具侧
// 必须挂出网闸门（默认拒绝），流水线侧没有工具身份可言（挂上去会把整轮
// 探索打哑），因此按**实例**分成两个 client，而不是按调用点临时切换。
func (c *BacktestClient) CloneWithTransport(rt http.RoundTripper) *BacktestClient {
	if c == nil || rt == nil {
		return c
	}
	clone := *c
	httpClone := *c.httpClient
	httpClone.Transport = rt
	clone.httpClient = &httpClone
	return &clone
}

// WithTransport 让客户端的所有出站请求走给定 transport（生产为
// tools.NetworkGuard：按工具声明放行、声明外拒绝并留痕）。
//
// nil 合法且等于「不注入」：装配方在审计面不可用时保持默认 transport，
// 而不是注入一个永远拒绝的闸门把整条工具链打哑。
func WithTransport(rt http.RoundTripper) Option {
	return func(a *authSettings) { a.transport = rt }
}

// LockedParams 是 core 回测入口的**参数锁定块**（V-40.P2 / E-V40-1 的 wire 形状）。
//
// 字段名逐条对齐 core `cmd/analysis/backtest_locked_params.go` 的 lockedParamsBlock，
// 三键全部必填（零值是合法值 —— 零成本口径是一份声明，缺键不是）。
//
// 这是**测量口径**而不是策略旋钮：成交时点、撮合滑点、佣金。core 的同步与异步
// 两条腿都在执行前比对「声明值 == 本次 run 实际生效值」，不一致就 400
// `locked_params_drift`；没有这个块就 400 `params_unlocked`。
//
// agent 侧锁值的**唯一来源**是 `pkg/ai/skill.SkillSpec.LockedParams`；本类型与
// 工具层都不代填默认值（代填会让「锁定」变成一句自述）。
type LockedParams struct {
	FillTiming     string  `json:"fill_timing"`
	SlippageRate   float64 `json:"slippage_rate"`
	CommissionRate float64 `json:"commission_rate"`
}

// ── 本金（initial_capital）─────────────────────────────────────────────
//
// AD-3 起 core 把「本金」从「有默认值 1e6」改成**必填**：未填与显式 0 都拒。
// 于是 agent 侧必须有一份可追的声明，而不是每个调用点顺手填一个数。
//
// 本仓的**唯一来源**是 `pkg/ai/yaml` 生成 / 解析出的配置里的
// `backtest.initial_capital`（意图未指定时生成器按 1e6 落成一份**可见的声明**，
// 写在 YAML 里、进 result.YAMLConfig，人能审阅）。本包不另造常量，也不代填：
// 缺了就是缺了，在出网之前拒绝。
//
// 传导为什么走 ctx：真正认识本金的是 pipeline（它解析 YAML），而下游端口
// （contracts.BacktestRunner / builtin.WalkForwardRunner）是跨仓冻结的签名，
// 装不下第四个参数。ctx 在本仓已是**运行期声明的既有通道**（入站 JWT、
// `pipeline.WithStockPool` / `WithDateRange` 都走它），所以本包沿用同一形状，
// 并且只做「搬运」——判定仍在 RunBacktest 的请求体上。

// ErrInitialCapitalInvalid 标记「这次回测请求没有一份合法的本金声明」。
//
// 它与 ErrBacktestRejected 的区别是**请求根本没发出去**：core 没有拒绝任何东西，
// 拒绝发生在本仓（否则就得多打一次出网，再把根因记成「core 400」）。
var ErrInitialCapitalInvalid = errors.New("backtest: initial_capital 缺失或不是正有限值（AD-3 起必填，本包不代填默认值）")

// WithInitialCapital 把本次运行**声明**的本金放进 ctx。
//
// 只该有一个调用点：pipeline 在解析完 YAML 之后（值取自
// `config.Backtest.InitialCapital`）。不要在装配期或每个调用点各填一份 ——
// 那样「本金来源」就又散开了。
func WithInitialCapital(ctx context.Context, capital float64) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, initialCapitalContextKey{}, capital)
}

// validateInitialCapital 是本金唯一的判定点：必须为**正有限值**。
//
// core 的 `BacktestRequest.Validate()` 与 engine 的入口用同一口径（未填与 0 都拒），
// 这里提前一步、在同一个进程里拒：发出去的请求要么本金合法，要么不发。
func validateInitialCapital(capital float64) error {
	if capital > 0 && !math.IsNaN(capital) && !math.IsInf(capital, 0) {
		return nil
	}
	return diag.WithCause(diag.OwnerPlatform, "client.RunBacktest",
		"回测请求体字段 initial_capital",
		fmt.Sprintf("本次请求没有一份合法的本金声明（得到 %v）：core 自 AD-3 起要求 initial_capital 为正有限值，未填与 0 都拒", capital),
		"从本次运行的 YAML 配置 backtest.initial_capital 取本金（pipeline 经 WithInitialCapital 下传），不要另填常量或默认值",
		ErrInitialCapitalInvalid)
}

// ── 锁定口径（locked_params）──────────────────────────────────────────

// WithLockedParams 把本次运行**派生自策略产物**的锁定口径放进 ctx。
//
// 与 WithInitialCapital 同一形状、同一理由：真正认识锁的是 pipeline（它解析
// 策略 YAML 并派生锁），而下游端口（contracts.BacktestRunner /
// pipeline.StrategyParamsRunner）是跨仓冻结的签名，装不下这个块。
//
// 只该有一个调用点：pipeline 在创建期派生完锁之后。不要在装配期或每个调用点
// 各拼一份 —— 那样「锁的来源」就又散开了。
func WithLockedParams(ctx context.Context, locked LockedParams) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, lockedParamsContextKey{}, locked)
}

// BacktestRequest 是 POST /api/backtest 的请求体。
//
// 字段名逐条对齐 core 的 `contracts.BacktestRequest`（`tellurion:docs/openapi.yaml`
// 的 BacktestRequest）：`strategy` 是 `binding:"required"` 的那个字段。
// **不要再出现 `strategy_name`** —— 那个名字不在契约里，core 会落到 400
// 「must provide strategy+stock_pool (old format) or strategy_id+universe」。
type BacktestRequest struct {
	Strategy  string   `json:"strategy"`
	StockPool []string `json:"stock_pool,omitempty"`
	StartDate string   `json:"start_date"`
	EndDate   string   `json:"end_date"`
	// InitialCapital 是初始资金。**必填**（core AD-3 / CONTRACTS-REQ-02）：
	// 未填与显式 0 都会被 core 400 拒绝，不再有「0 ⇒ 默认 1e6」的兜底。
	// **不加 omitempty** —— 缺键就是缺声明，而这里要让它看得见地缺。
	// 协议轮次由探索 handler 把冻结的 `base_run_spec.initial_capital` 放进
	// ctx（WithInitialCapitalInContext）；legacy 轮次由 runner 的部署默认兜底。
	InitialCapital float64 `json:"initial_capital"`
	// StrategyParams 是 run 级参数覆写（QT-20）。pipeline 用它提交
	// expression_template 的表达式与仓位/风控参数，生效值仍由 core 按
	// 「清单默认 ⊕ 覆写」解析。
	StrategyParams map[string]any `json:"strategy_params,omitempty"`
	// LockedParams 是参数锁定块（V-40.P2）。nil 表示**没有声明锁**：请求照发，
	// core 会以 400 `params_unlocked` 拒绝（本包不代填、也不静默丢字段）。
	LockedParams *LockedParams `json:"locked_params,omitempty"`
}

// BacktestResponse 承载 core 的**三种**响应形状（同一组契约的三种包装）：
//
//  1. POST /api/backtest：`contracts.BacktestResponse` **平铺** —— status / error /
//     invalid_reasons 与指标同层，没有 `result` 键。
//  2. POST /api/backtest 的 202 异步分支：`{"job_id","status"}`。
//  3. GET /api/backtest/:id：job 表的一行（core `pkg/backtest/job.Job`），结果嵌在
//     `result` 里，且 job 行的 status 是**生命周期**（pending/running/completed/failed），
//     不是引擎裁定。两条落盘路径对 invalid 的处理并不一致：**同步**通道
//     `SaveSyncResult` 把带 status 的完整响应写进 result、job 行写 completed；
//     **异步**通道的 invalid 走 `UpdateJobFailed`（job 行 failed、结果体丢弃，
//     core `pkg/backtest/job/job.go:493`）。所以能读到嵌套 result 时，结论以
//     `result.status` 为准；读不到 result 时不能拿 job 的 completed 冒充成功。
//
// 旧实现只认 `result` 嵌套形状，于是同步 POST 的 200 响应解出来 Result 恒 nil
// （REV-01-A ① 的漂移），调用方再一读指标就是 nil-deref。
//
// 字段名对齐 `contracts.BacktestResponse`；`error` / `invalid_reasons` /
// `universe_max_size` 三项 core 的 openapi.yaml **今天漏登记**（contracts 里有、
// openapi 里没有），登记在 `openapiKnownGaps`，core 补登记后对拍测试会提醒删掉。
type BacktestResponse struct {
	ID     string          `json:"id"`
	JobID  string          `json:"job_id,omitempty"` // 202 异步分支：{"job_id","status"}（openapi post /api/backtest 的 202 内联 schema）
	Status string          `json:"status"`
	Error  string          `json:"error,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`

	StartDate       string                  `json:"start_date,omitempty"`
	EndDate         string                  `json:"end_date,omitempty"`
	TotalReturn     float64                 `json:"total_return,omitempty"`
	AnnualReturn    float64                 `json:"annual_return,omitempty"`
	SharpeRatio     float64                 `json:"sharpe_ratio,omitempty"`
	SortinoRatio    float64                 `json:"sortino_ratio,omitempty"`
	MaxDrawdown     float64                 `json:"max_drawdown,omitempty"`
	MaxDrawdownDate string                  `json:"max_drawdown_date,omitempty"`
	WinRate         float64                 `json:"win_rate,omitempty"`
	TotalTrades     int                     `json:"total_trades,omitempty"`
	WinTrades       int                     `json:"win_trades,omitempty"`
	LoseTrades      int                     `json:"lose_trades,omitempty"`
	AvgHoldingDays  float64                 `json:"avg_holding_days,omitempty"`
	CalmarRatio     float64                 `json:"calmar_ratio,omitempty"`
	PortfolioValues []domain.PortfolioValue `json:"portfolio_values,omitempty"`
	Trades          []domain.Trade          `json:"trades,omitempty"`
	InvalidReasons  []string                `json:"invalid_reasons,omitempty"`
	UniverseMaxSize *int                    `json:"universe_max_size,omitempty"`
}

// K9 三值（冻结于 core `pkg/backtest/contracts/contracts.go` 的 Status* 常量与
// 「ResultSpec 冻结（K9）」注记：status 是调用方的**唯一**判据，三值属响应层，
// 不下沉进 domain.BacktestResult —— 那条裁决是 OBS-01-R2 的 (b)）。
// 本包只**声明取值**，不重算 status，也不新增第四值。
const (
	StatusCompleted = "completed"
	StatusInvalid   = "invalid"
	StatusFailed    = "failed"
)

// InvalidReasons 的稳定 Code（C1 映射：degraded 语义并入 invalid，不引入第四值）。
// 源码今天还没有生产者（core QT-10 / QT-15 待落），消费侧先按契约把判读收在这里；
// 未登记的 Code 原样透传，不猜、不翻译。
const (
	InvalidReasonDataGapSkipped    = "data_gap_skipped"
	InvalidReasonSessionTerminated = "session_terminated"
)

// 作业态取值（GET /api/backtest/:id 打的是 job 表，见 core pkg/backtest/job/job.go 的 Job.Status）：
// pending / running 不是 K9 三值之一，它是「还没跑完」，与 invalid（跑完了但结果无效）是两件事。
const (
	JobStatusPending = "pending"
	JobStatusRunning = "running"
)

// BacktestOutcome 是三值响应的**原样透传**（OBS-01-R2-A ③-1）。
//
// 三值语义（照 core 冻结口径，不改）：
//   - completed：结果可信，Result 有内容；
//   - invalid：结果可解释、不可当成功；`Result.InvalidReasons` 由引擎挂 Code，客户端只读不重算；
//   - failed：故障；`Error` 必填，同时以 error 返回（errors.Is(err, ErrBacktestFailed)），
//     让既有调用点照常中止，且不把它当成可重试的传输错误。
type BacktestOutcome struct {
	Result *domain.BacktestResult
	Status string
	Error  string
	JobID  string
}

// Succeeded 只认 completed（C1 的下游判据：「只接受 completed 为成功」）。
// invalid / failed / 作业态 / 空值一律 false —— 这不是便利函数，是把判据收在一处，
// 免得三个调用点各自写一遍「err == nil 就当成功」。
func (o *BacktestOutcome) Succeeded() bool {
	return o != nil && o.Status == StatusCompleted && o.Result != nil
}

// InvalidReasons 读引擎挂上去的 Code 列表（③-3：不在客户端重算无效原因）。
// Result 为 nil 时返回空切片而不是 panic —— 作业态与 failed 都可能是这个形状。
func (o *BacktestOutcome) InvalidReasons() []string {
	if o == nil || o.Result == nil {
		return nil
	}
	return o.Result.InvalidReasons
}

// HasInvalidReason 判断引擎是否用某个稳定 Code 判了无效。
// 未登记的新 Code 不会被猜成某个已知语义：这里只做精确匹配，其余由 InvalidReasons 原样交出。
func (o *BacktestOutcome) HasInvalidReason(code string) bool {
	for _, c := range o.InvalidReasons() {
		if c == code {
			return true
		}
	}
	return false
}

// classify 把「拿到了一份响应」这个事实变成 (outcome, error)。
//
// fromJob 区分 GET /api/backtest/:id（job 行，结果必须在嵌套 result 里）与
// POST /api/backtest（平铺体）。两者形状相似，但「completed 却没有 result」
// 在 job 通道是残缺响应，不能当成功；靠调用方传入来源，不靠字段猜。
//
// 错误语义只在这里收口：
//   - Error 非空（K9：failed ⇒ Error 必填）→ 带 outcome 一起返回 ErrBacktestFailed，
//     既有调用点的 `if err != nil` 语义逐字节不变；
//   - status 不是三值也不是作业态 → fail-closed 报错，点名收到的值。
//     空 status 尤其危险：旧落盘结果没记状态，把它当 completed 就是伪造判据；
//   - job 行 completed 但结果没记 status → fail-closed（K9：不许用间接信号推断成功）；
//   - job 行 completed / invalid 却没有 result → fail-closed（缺失不是空结果）；
//   - job.result 解不动 / 日期读不懂 → 报错（契约违约，不落零值）。
//
// invalid / completed 都返回 nil error —— 无效是一个**结果属性**不是故障，
// 调用方读 Succeeded()/Status 自己判。
func (r *BacktestResponse) classify(fromJob bool) (*BacktestOutcome, error) {
	jobID := r.ID
	if jobID == "" {
		jobID = r.JobID // 202 异步分支只有 job_id
	}
	outcome := &BacktestOutcome{Status: r.Status, Error: r.Error, JobID: jobID}
	payload := r

	inner, nested, err := r.nestedResult()
	if err != nil {
		return outcome, err
	}
	if nested {
		payload = inner
		// 结果自带的 status 是引擎裁定，优先于 job 行的生命周期状态。
		if inner.Status != "" {
			outcome.Status = inner.Status
		}
		if inner.Error != "" {
			outcome.Error = inner.Error
		}
		// job 行 completed 只说明「作业跑完了」；结果没记 status 时，
		// 把它当 completed 就是用间接信号伪造判据（K9 明令禁止）。
		if inner.Status == "" && r.Status == StatusCompleted {
			return outcome, fmt.Errorf(
				"job %q 状态是 completed，但落盘结果没记 status（ResultSpec 要求 status 必填）：不能当成功", r.ID)
		}
	} else if fromJob && (r.Status == StatusCompleted || r.Status == StatusInvalid) {
		return outcome, fmt.Errorf(
			"job %q 状态是 %q，但没有 result：作业完成不等于结果存在，不能当成功", r.ID, r.Status)
	}

	switch outcome.Status {
	case JobStatusPending, JobStatusRunning:
		return outcome, fmt.Errorf("backtest 还没跑完（status=%q, job_id=%q），用 GetBacktestResult 取结果", outcome.Status, outcome.JobID)
	}

	// 只有跑完的两种形态才有结果可交；failed / 未知值不构造零值 Result，免得调用方拿它去打分。
	if outcome.Status == StatusCompleted || outcome.Status == StatusInvalid {
		res, err := payload.toDomain()
		if err != nil {
			return outcome, err
		}
		outcome.Result = res
	}

	return outcome, classifyStatus(outcome)
}

// nestedResult 解出 GET /api/backtest/:id 的 job.result；平铺形状（POST）返回 present=false。
func (r *BacktestResponse) nestedResult() (*BacktestResponse, bool, error) {
	raw := bytes.TrimSpace(r.Result)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, false, nil
	}
	var inner BacktestResponse
	if err := json.Unmarshal(raw, &inner); err != nil {
		return nil, true, fmt.Errorf("job.result 不符合 BacktestResponse 形状: %w", err)
	}
	return &inner, true, nil
}

// toDomain 把线上指标映射成 domain.BacktestResult（日期字段 core 发的是 2006-01-02）。
// 读不懂的日期直接报错而不是落零值：零值会被下游读成「1970 年」，那是伪造数据。
func (r *BacktestResponse) toDomain() (*domain.BacktestResult, error) {
	start, err := parseWireDate("start_date", r.StartDate)
	if err != nil {
		return nil, err
	}
	end, err := parseWireDate("end_date", r.EndDate)
	if err != nil {
		return nil, err
	}
	// AD-8（contracts v0.17.0）：`max_drawdown_date` 是 `*time.Time` —— 键省略
	// 或空串 = 无回撤/未计算。**不折成零时刻**：零时刻既不是合法交易日，也会被
	// 导出侧当真实日期渲染成 0001-01-01。
	var maxDD *time.Time
	if r.MaxDrawdownDate != "" {
		parsed, err := parseWireDate("max_drawdown_date", r.MaxDrawdownDate)
		if err != nil {
			return nil, err
		}
		maxDD = &parsed
	}
	return &domain.BacktestResult{
		StartDate:       start,
		EndDate:         end,
		TotalReturn:     r.TotalReturn,
		AnnualReturn:    r.AnnualReturn,
		SharpeRatio:     r.SharpeRatio,
		SortinoRatio:    r.SortinoRatio,
		MaxDrawdown:     r.MaxDrawdown,
		MaxDrawdownDate: maxDD,
		WinRate:         r.WinRate,
		TotalTrades:     r.TotalTrades,
		WinTrades:       r.WinTrades,
		LoseTrades:      r.LoseTrades,
		AvgHoldingDays:  r.AvgHoldingDays,
		CalmarRatio:     r.CalmarRatio,
		PortfolioValues: r.PortfolioValues,
		Trades:          r.Trades,
		UniverseMaxSize: r.UniverseMaxSize,
		InvalidReasons:  r.InvalidReasons,
	}, nil
}

func parseWireDate(field, v string) (time.Time, error) {
	if v == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{"2006-01-02", time.RFC3339} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("响应 %s=%q 不是可识别的日期（core 契约是 2006-01-02）", field, v)
}

// classifyStatus 是判读的第二段：错误语义只在这里收口。
func classifyStatus(o *BacktestOutcome) error {
	if o.Error != "" {
		return fmt.Errorf("%w: %s", ErrBacktestFailed, o.Error)
	}
	switch o.Status {
	case StatusCompleted, StatusInvalid:
		return nil
	case StatusFailed:
		// failed 却带不出 Error：core 的不变量是「failed ⇒ Error 必填」，走到这里说明响应残缺。
		return fmt.Errorf("%w: status=failed 但响应没带 error 字段", ErrBacktestFailed)
	default:
		return fmt.Errorf("未知的 backtest status %q（K9 只定义 completed / invalid / failed）", o.Status)
	}
}

// RunBacktest executes a backtest via the API.
//
// 返回的 *BacktestOutcome 在「拿到了响应」的所有分支上都非 nil（包括 failed），
// 传输层 / 解码 / HTTP 4xx-5xx / 缺凭证 才是 (nil, error)。
//
// 本金（AD-3）在**出网之前**校验：缺声明 / 为 0 / 非有限值一律返回
// ErrInitialCapitalInvalid 且不发请求 —— 发出去只会换回 core 的 400，
// 还会把「本仓没声明本金」记成「core 拒绝了这次运行」。
func (c *BacktestClient) RunBacktest(ctx context.Context, req BacktestRequest) (*BacktestOutcome, error) {
	if err := validateInitialCapital(req.InitialCapital); err != nil {
		return nil, err
	}

	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	httpReq, err := c.newAPIRequest(ctx, http.MethodPost, "/api/backtest", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		// 4xx 的原因必须留证：三个锁定码（params_unlocked / locked_params_invalid /
		// locked_params_drift）靠 code 分类，吞成一句「status 400」会让「锁被覆盖」
		// 看起来和「参数写错」一样。
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, newBacktestRejectedError(resp.StatusCode, msg)
	}

	var btResp BacktestResponse
	if err := json.NewDecoder(resp.Body).Decode(&btResp); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return btResp.classify(false)
}

// GetBacktestResult polls for a backtest result by job ID
func (c *BacktestClient) GetBacktestResult(ctx context.Context, jobID string) (*BacktestOutcome, error) {
	httpReq, err := c.newAPIRequest(ctx, http.MethodGet, "/api/backtest/"+url.PathEscape(jobID), nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == 404 {
		return nil, fmt.Errorf("backtest job not found: %s", jobID)
	}
	if resp.StatusCode >= 400 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, newBacktestRejectedError(resp.StatusCode, msg)
	}

	var btResp BacktestResponse
	if err := json.NewDecoder(resp.Body).Decode(&btResp); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	// job 表的标识字段叫 `id` 不是 `job_id`；id 缺失时用调用方问的那个 jobID 回填。
	if btResp.ID == "" {
		btResp.ID = jobID
	}
	return btResp.classify(true)
}

// PurgeEmbargo 是训练段与测试段之间的泄漏隔离带（交易日粒度），对应 core 的
// `walkforward.PurgeEmbargoSpec`。字段名逐条对齐线上 snake_case。
//
// 这是 core V-27 起的**必填**参数：缺字段、两项皆 0、任一为负都会换回 400 且
// 不产出报告。本类型只负责线上形状，不在客户端代填默认值 —— 生效值必须是
// 调用方显式给出的输入。
type PurgeEmbargo struct {
	PurgeDays   int `json:"purge_days"`
	EmbargoDays int `json:"embargo_days"`
}

// Gap 返回训练段与测试段之间应空出的交易日总数。
func (p PurgeEmbargo) Gap() int { return p.PurgeDays + p.EmbargoDays }

// WalkForwardRequest 是 `POST /api/walkforward` 的请求体。
//
// 字段逐条对齐 core 的 `walkforward.WalkForwardRequest`：**没有 index_code**
// （该 DTO 是 core 自有类型，只收 stock_pool）；`strategy_params` 由 QT-68
// 补齐，每个窗口的 train/test 两段原样带上它。
type WalkForwardRequest struct {
	Strategy  string   `json:"strategy"`
	StockPool []string `json:"stock_pool,omitempty"`
	StartDate string   `json:"start_date"`
	EndDate   string   `json:"end_date"`
	// InitialCapital 同 BacktestRequest：core 的 walkforward 入口同样必填（AD-3）。
	InitialCapital    float64                  `json:"initial_capital"`
	StrategyParams    map[string]any           `json:"strategy_params,omitempty"`
	WalkForwardParams domain.WalkForwardParams `json:"walk_forward_params"`
	// PurgeEmbargo 必填（V-27 fail-closed）。刻意不加 omitempty：请求体里必须
	// 看得见这项输入，而不是靠「没写」隐式表示「按 0 跑」。
	PurgeEmbargo PurgeEmbargo `json:"purge_embargo"`
}

// oos_status 取值（core `cmd/analysis/walkforward_leakage.go` 的枚举）。
const (
	// OOSStatusLocked 服务端已为该身份签发/复判测试窗锁，且隔离带 gap >= 1。
	OOSStatusLocked = "locked"
	// OOSStatusUnlocked 没有测试窗锁（批量侧就是这一类），报告不得声称 OOS 有效。
	OOSStatusUnlocked = "unlocked"
)

// WalkForwardPurgeEmbargoAttestation 是本次运行真正生效的隔离带及其来源。
type WalkForwardPurgeEmbargoAttestation struct {
	PurgeDays   int    `json:"purge_days"`
	EmbargoDays int    `json:"embargo_days"`
	GapDays     int    `json:"gap_days"`
	Source      string `json:"source"`
}

// WalkForwardTestWindowLockAttestation 是测试窗锁的状态（谁签发、几折、何时）。
type WalkForwardTestWindowLockAttestation struct {
	Locked   bool   `json:"locked"`
	Digest   string `json:"digest,omitempty"`
	Folds    int    `json:"folds,omitempty"`
	Issuer   string `json:"issuer,omitempty"`
	IssuedAt string `json:"issued_at,omitempty"`
}

// WalkForwardLeakageControl 是 core 并入 200 响应的 `leakage_control` 自证块（V-27）。
//
// 只有 `oos_valid=true` 且 `oos_status=locked` 的报告才可以当作样本外证据；
// 拒绝态（缺隔离带 / 改参）是 400 且不产出报告，因此不会解到这个结构体。
type WalkForwardLeakageControl struct {
	PurgeEmbargo   WalkForwardPurgeEmbargoAttestation   `json:"purge_embargo"`
	TestWindowLock WalkForwardTestWindowLockAttestation `json:"test_window_lock"`
	OOSValid       bool                                 `json:"oos_valid"`
	OOSStatus      string                               `json:"oos_status"`
	Warnings       []string                             `json:"warnings,omitempty"`
}

// Sealed 是「这份报告的样本外结论立得住」的唯一判据。
//
// 三个条件缺一不可：自证块存在、core 标记 oos_valid、状态是 locked。
func (c *WalkForwardLeakageControl) Sealed() bool {
	return c != nil && c.OOSValid && c.OOSStatus == OOSStatusLocked
}

// WalkForwardOutcome 是一次成功 walk-forward 响应的两个部分。
//
// LeakageControl 为 nil 表示响应里**没有**自证块（旧 core 或非本端点产出）：
// 那不是「默认有效」，调用方必须按未锁定处理。
type WalkForwardOutcome struct {
	Report         *domain.WalkForwardReport
	LeakageControl *WalkForwardLeakageControl
}

// ErrWalkForwardRejected 标记 core 以非 200 拒绝了这次 walk-forward 请求
// （400 参数非法 / 测试窗改参、500 窗口执行失败）。判据用
// errors.Is(err, ErrWalkForwardRejected)，不要去比错误文案。
var ErrWalkForwardRejected = errors.New("walk-forward rejected")

// WalkForwardRejectedError 带上 HTTP 状态码与 core 回的原因原文。
//
// 400 的文案由 core 点名非法项（`purge_embargo is required: ...`、
// `purge_days 不能为负：-1`、`测试窗已锁定（...）`），这里原样透出，不翻译、
// 不概括成「参数错误」。
type WalkForwardRejectedError struct {
	StatusCode int
	Message    string
}

func (e *WalkForwardRejectedError) Error() string {
	return fmt.Sprintf("walk-forward API returned status %d: %s", e.StatusCode, e.Message)
}

func (e *WalkForwardRejectedError) Unwrap() error { return ErrWalkForwardRejected }

// RunWalkForward 提交一次 walk-forward（D24 第 8 类粗粒度动作，裁-12）。
//
// 响应是 core 的 `domain.WalkForwardReport` + 并入的 `leakage_control` 自证块
// （200）。错误语义：400（参数非法，点名键）、500（窗口执行失败）—— 两者都
// 原样透出 core 的文案，不在本仓改写。
func (c *BacktestClient) RunWalkForward(ctx context.Context, reqBody WalkForwardRequest) (*WalkForwardOutcome, error) {
	body, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal walk-forward request: %w", err)
	}

	httpReq, err := c.newAPIRequest(ctx, http.MethodPost, "/api/walkforward", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("walk-forward request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, &WalkForwardRejectedError{
			StatusCode: resp.StatusCode,
			Message:    errorMessage(msg),
		}
	}

	// 报告自带 MarshalJSON（NaN/Inf ⇒ null + undefined_metrics），但**没有**
	// UnmarshalJSON，所以嵌入后按字段正常解码；自证块是同级的第二个键。
	var body200 struct {
		domain.WalkForwardReport
		LeakageControl *WalkForwardLeakageControl `json:"leakage_control"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body200); err != nil {
		return nil, fmt.Errorf("failed to decode walk-forward response: %w", err)
	}
	return &WalkForwardOutcome{
		Report:         &body200.WalkForwardReport,
		LeakageControl: body200.LeakageControl,
	}, nil
}

// errorMessage 从 core 的错误响应体里取出给人看的原因。
//
// core 的错误体固定是 `{"error": "<文案>", "code": "<码>"}`（httpserver.writeError），
// 文案本身就是「哪一项不合法」。解析不出来时退回原始文本 —— 总之不能把原因吞成
// 一句「请求失败」。
func errorMessage(raw []byte) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return "(响应体为空，core 未给出原因)"
	}
	var payload struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if err := json.Unmarshal([]byte(trimmed), &payload); err == nil && payload.Error != "" {
		if payload.Code != "" {
			return payload.Error + " (code=" + payload.Code + ")"
		}
		return payload.Error
	}
	return trimmed
}

// Health checks if the backtest service is healthy.
// /health 是公开运维面，不适用 API 的凭证门槛（不走 newAPIRequest）。
func (c *BacktestClient) Health(ctx context.Context) error {
	endpoint := c.baseURL + "/health"

	httpReq, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("health check failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return fmt.Errorf("health check returned status %d", resp.StatusCode)
	}

	return nil
}

// newAPIRequest 建一个带凭证的 API 请求；无凭证且未显式允许 loopback 开发时**不发请求**。
func (c *BacktestClient) newAPIRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if err := c.authorize(req); err != nil {
		return nil, err
	}
	return req, nil
}

func (c *BacktestClient) authorize(req *http.Request) error {
	return c.auth.authorize(req, c.baseURL)
}

func isLoopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
