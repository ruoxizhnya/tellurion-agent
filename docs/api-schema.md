---
status: active
last-verified: 2026-12-07
verified-by: 2026-12-07 M0 补做 —— 新增 `GET /api/explore/runs/{runID}/research-contexts`（三态读回）+ 出网回测请求补 `initial_capital` / `locked_params`；此前：裁决 2026-11-11 —— 本文升级为四组端点的**唯一完整定义**（参数 / 响应 / 错误码），并钉住 core 侧只做纯反代 + `x-served-by: agent`；此前补 `/readyz` / `/api/readyz`（`cmd/ai/readyz.go` 实际注册）、QT-32-A promote 闸门与留痕 fail-closed、QT-32-B 字段实况
---

# API Schema — tellurion-agent

> **契约地位**：HTTP（ai-service，默认 :8086）。

**这四组的契约权威就是本文**（2026-11-11 裁决）：`/api/{copilot,pipeline,explore,tools}` 的唯一完整定义在这里，core 侧只做纯反代。core 的 `openapi.yaml` 若仍列这些路径，只是前端索引，以本文为准；改端点 = 改本文 + 本仓实现。
> 本文件是**本仓对外接口的唯一真相源**。代码与它不一致时，先判断谁错：契约错 → 改本文 + 立 ADR；实现错 → 改代码。
> 跨仓消费方（core / agent / ui / 其他服务）按本文件编码，**不读本仓实现**。

## 1. 接口面

> **真相源归属（2026-11-11 裁决）**：`/api/{copilot,pipeline,explore,tools}` 的**实现与契约都在本仓**（ai-service，缺省 :8086）。core 的 analysis-service 对这四个前缀**只做纯反代**：不重新定义参数、响应或错误码，只转发并在响应上加 `x-served-by: agent`。core 侧保留的是反代入口与这一个头，**不是第二份定义**。改契约 = 只改本文 + 本仓实现；core 侧无需跟改。

| 方法 | 路径 | 用途 |
|---|---|---|
| POST | `/api/explore/runs` | 启动一轮探索（实验循环），立即返回 `run_id` |
| GET | `/api/explore/runs/{runID}` | 查状态（快照） |
| GET | `/api/explore/runs/{runID}/stream` | SSE 推状态（`progress` / `complete`） |
| GET | `/api/explore/runs/{runID}/research-contexts` | 读回**已落库**的研究坐标（三态 present / legacy_unfrozen / invalid） |
| POST | `/api/explore/runs/{runID}/stop` | 停止（只停调度，不 cancel 已开跑的回测） |
| POST | `/api/explore/runs/{runID}/steer` | G2 指方向：把人的约束注入后续尝试 |
| POST | `/api/explore/runs/{runID}/attempts/{seq}/ask` | G3 追问：针对被放弃尝试的证据问答 |
| POST | `/api/explore/runs/{runID}/attempts/{seq}/mark` | G4 标记：结果流上的轻量标注（derive/promote） |
| GET | `/api/explore/review/pending` | 待审阅数（core `/api/review/pending` 的 `ai_explore` 源） |
| POST | `/api/copilot/generate` | 自然语言 → 代码生成（异步 job） |
| GET | `/api/copilot/generate/{job_id}` | 生成任务状态 |
| GET | `/api/copilot/stats` | Copilot 生成统计（接受率） |
| POST | `/api/pipeline/run` | 跑 pipeline（同步返回整条结果） |
| GET | `/api/pipeline/jobs` · `/jobs/{id}` | pipeline 任务列表 / 详情 |
| GET | `/api/pipeline/experiments/count` | 累计实验计数（由 `ai.experiments` 行派生） |
| POST | `/api/pipeline/adoption` | 记录一次人工干预/采纳裁决（`ai.adoption_ledger`） |
| GET | `/api/pipeline/calibration` | 校准误差 + holdout 命中率 |
| GET | `/api/tools` · `/api/tools/{name}` | 工具注册表 |
| POST | `/api/tools/{name}` | 执行工具 |
| GET | `/healthz` · `/health`（兼容别名） · `/metrics` | 运维面（存活 / 指标） |
| GET | `/readyz` · `/api/readyz` | 就绪面：DB ping + `ai.*` 迁移关键表；未就绪 503，`/healthz` 仍 200 |

> 这四族（copilot / pipeline / explore / tools）是对外全部；**没有第五族**。加族要先改 openapi 与本文。
> 路径前缀：`explore` / `copilot` / `pipeline` 挂 `/api/*`；`tools` 同时接受 `/api/tools` 与 `/api/tools/`（尾斜杠变体）。

### 1.0 鉴权三态（`cmd/ai/lifecycle.go::decideAuthStartup`）

启动期一次性裁决，进程生命周期内不再变化；口径与其余五仓统一：

| 态 | 条件 | 行为 |
|---|---|---|
| 1. 全闸 | `JWT_SECRET` 非空 | 中间件校验 token；写面按 `role` 做 RBAC |
| 2. 降级（`auth_unavailable`） | 无 secret + `AUTH_INSECURE=true` + 回环绑定 + 无显式声明 | 进程能起；**读面公开**；**全部写方法与工具执行一律 503** `{"code":"auth_unavailable"}` |
| 3. 放开 | 无 secret + `AUTH_INSECURE=true` + `AUTH_INSECURE_EXPOSURE=loopback-published` | 整体放行；启动 WARN 同时点名「写面无鉴权」与**实际绑定地址**，非回环（含空 host）追加「已对外暴露」；回环绑定时再叠逐请求来源门 |

- 「非回环绑定 + 无 secret + 无声明」**直接拒绝启动**（容器绑 `0.0.0.0` 时不再出现「什么门都不装」）。
- 第 2 态的判定按 **HTTP 方法**：`GET`/`HEAD`/`OPTIONS` 公开，其余方法 503；新增写端点无需来本文登记。
- 第 3 态是**双开关**（ADR-025）：只给 `AUTH_INSECURE_EXPOSURE` 而不设 `AUTH_INSECURE=true` 不算放开。
- 第 3 态 WARN 的绑定地址由 `server.host:server.port` 直接插值；`AUTH_INSECURE_EXPOSURE=loopback-published` 标注为**声明**（发布层约定），不代表运行期保证。回环绑定不得再说 loopback-only，非回环绑定必须明说已对外暴露。
- 工具执行还有一层按副作用等级的路由内 RBAC（见 §1.4）；无鉴权（第 2 态）时不会 `return true` 放行，而是同样 503。

### 1.1 Explore（`cmd/ai/handlers_explore.go`）

**`POST /api/explore/runs`** — 请求体 `StartExploreRequest`：

| 字段 | 类型 | 必填 | 默认 | 说明 |
|---|---|---|---|---|
| `description` | string | 是 | — | 自然语言目标，例如「做一个动量策略」 |
| `max_tries` | int | 否 | `20` | `<=0` 时取 20 |
| `lookback_min` | int | 否 | `5` | 回看窗口搜索下界；`<=0` 时取 5 |
| `lookback_max` | int | 否 | `250` | 上界；`<=lookback_min` 时取 250。**带 `start_date`/`end_date` 时还会按该窗口实际可用的 bar 数收敛**（见下） |
| `seed` | int64 | 否 | 墙上时钟 | 提议器随机种子；实际使用值在响应 / 状态 / 日志回显 |
| `proposer` | string | 否 | `tpe` | 仅 `tpe` / `mcts`；其他值 400 |
| `start_date` / `end_date` | string | 否 | YAML 默认 | 回测区间（`YYYY-MM-DD`），必须成对给出 |
| `stock_pool` | string[] | 否 | 空 | 显式票池；给了就不再解析 universe 别名 |
| `protocol_ref` | object | 否 | 空 | V3.0 M0：`{protocol_id, version, content_hash}` 协议三元组。给出时按**冻结协议**重放（见下） |

**协议化研究（V3.0 M0-01）**：给出 `protocol_ref` 时，启动前从 orchestration 读回 `ResearchProtocol`、从 data 读回 `UniverseSpec`，并逐项校验：

- `content_hash` 必须与已登记协议一致；不一致 → `409`（点名 `content_hash`）；协议/宇宙不存在 → `404`；
- 请求的 `start_date` / `end_date` / `stock_pool` / `lookback_min` / `lookback_max` 只允许与冻结值一致（票池按集合逐项相等），任何覆盖 → `400` 并点名字段。**成本与参数空间没有请求字段**（`StartExploreRequest` 不收 `commission_rate` / `slippage_rate` / `parameter_space`），因此结构上不可覆盖；owner 侧 replay 的请求体同样只有 `idempotency_key` / `trial_id`，多传字段在传输层即 `400`；
- `max_tries` 超过 `trial_budget.max_trials`（按 attempt 计数）→ `409` `trial_budget_exhausted`；owner 侧预算耗尽时 replay 同样 `409 trial_budget_exhausted`；
- 每次尝试向 orchestration 登记一次 replay（幂等键 `run_id#seq`），返回的 `trial_id` 写进该次尝试的 `research_context`；登记失败则该次尝试失败可见（`error` 带服务端原文），不伪造坐标；
- 读面/受理无凭证时 `401`（fail-closed，**无 loopback 匿名例外**）；协议读面未装配（`research_service.url` 为空）时带 `protocol_ref` 的请求 `503`。

**owner 读面形状（2026-12-07 C2 联调定案）**：orchestration `GET /api/research/protocols/{id}/{version}` 与 data `GET /internal/research/universes/{id}/{version}` 给的是**身份 + `canonical`**（外加协议侧 `frozen_at`），不是契约对象本身。`pkg/ai/client` 把 `canonical` 原样还原成对象字节、补回 `content_hash` / `frozen_at` 两个派生字段（契约规定它们**不**参与 canonical；canonical 里若出现这两个键即判读面漂移并拒绝），再交契约的严格入口 `ParseResearchProtocol` / `ParseUniverseSpec`（未知字段拒绝 + `content_hash` 重算比对）。**本仓不重算 canonical、不自己算 hash**；读面缺 `canonical` / `content_hash` / `frozen_at` 一律拒绝，不按 ref 猜对象、不用当前时间伪造冻结时刻。

**owner 状态码映射**（`classifyResearchStatus` 按 `code` 分流，不按状态码一刀切；`researchFailureStatus` 再映射成本端点状态码）：

| owner `code` | 哨兵 | 本端点 |
|---|---|---|
| `hash_mismatch` / `ref_hash_mismatch` | `ErrResearchHashMismatch` | `409` |
| `trial_budget_exhausted` | `research.ErrTrialBudgetExhausted` | `409` |
| `universe_unavailable` / `universe_not_research_only` / `research_conflict` / `legacy_unfrozen` / `idempotency_conflict` | `ErrResearchConflict` | `409` |
| `ref_not_found` / `research_not_found` | `ErrResearchNotFound` | `404` |
| `calendar_unavailable` / `walkforward_unavailable` / `universe_resolver_unavailable` / `window_lock_unavailable` / `kernel_filter_unavailable` / `auth_unavailable` / `dependency_unavailable` | `ErrResearchUnavailable` | `503` |
| `401`（无凭证 / token 无效） | `ErrResearchUnauthorized` | `401` |
| `403`（角色不足） | `ErrResearchForbidden` | `403` |
| 其余非 2xx / 解码失败 | `ErrResearchRejected`（文案逐字带服务端原文） | `502` |

不带 `protocol_ref` 的请求是 `legacy/unfrozen`：行为不变，但轮次读面写 `registration_mode=legacy_unfrozen`，**每次尝试不写 `research_context`**（契约 `ResearchContext` 只有 `retrospective_replay` 一态），不可晋级。

**lookback 上界派生（EXPLORE-LOOKBACK-BAR-BOUND）**：带显式区间时，`lookback_max` 取 `min(请求上界, 窗口可用 bar 数 - 1)`。`1` 是默认信号模板的最小 bar 余量（`ts_pct_change(close,N)` 需 `N+1` 根）；窗口连最小 lookback（5）都支撑不了时 400，不启动一轮注定 `zero_trades` 的探索。bar 数取自 tellurion-data 的 `GET /api/v1/trading/calendar`（与成分股读取同一条匿名只读通道）。不传区间时沿用 5..250（YAML 默认区间远超 250 根）。

响应 `200`：`{"run_id": "<uuid>", "max_tries": <int>, "seed": <int64>, "proposer": "<tpe|mcts>", "start_date": "<YYYY-MM-DD|空>", "end_date": "<YYYY-MM-DD|空>", "stock_pool_size": <int>, "lookback_min": <int>, "lookback_max": <int>, "window_bars": <int>, "registration_mode": "<retrospective_replay|legacy_unfrozen>", "evidence_eligibility": "research_only"}`。`lookback_min` / `lookback_max` 是实际生效的搜索区间；`window_bars` 是窗口可用 bar 数（`0` = 未按窗口派生）。协议轮次另带 `protocol_ref` / `wfa_plan` / `purge_embargo` / `trial_budget`，这几项都取自冻结协议，不是请求值。
错误：`400`（JSON 非法 / 未知 proposer / 窗口过短 / `lookback_min` 超过派生上界 / `description` 疑似非 UTF-8 编码或已被错误转码 —— 后者在启动前拒绝，错误信息点名编码问题并要求以 UTF-8 重发）；`503`（窗口 bar 数读面未装配或读取失败 —— 不静默退回 250）。

**`GET /api/explore/runs/{runID}`** — 响应 `200` `ExploreStatusResponse`：

| 字段 | 类型 | 说明 |
|---|---|---|
| `run_id` | string | 本轮标识 |
| `running` | bool | 是否仍在跑 |
| `stopped` | string | 仅停止后出现 |
| `attempts` | `AttemptView[]` | 逐次尝试（见下） |
| `best_seq` | int? | 当前最优尝试序号，无则省略 |
| `seed` | int64 | 本轮实际种子 |
| `proposer` | string | 本轮提议器 |

`AttemptView`：`seq`(int) / `num_trials`(int) / `hypothesis`(string) / `params`(object) / `experiment_id`(int64) / `sharpe`(float) / `ok`(bool) / `error`(string, 仅失败) / `verdict`(object, 仅成功尝试；失败为 null) / `research_context`(object, V3.0 M0；见下)。`num_trials` 是统计维实际使用的累计尝试数（含持久化基数），与进程内 `seq` 不同：重启后 `seq` 归零，`num_trials` 不会。

`research_context`（`registration_mode` / `evidence_eligibility` / `protocol_ref` / `trial_id`，契约 `research.ResearchContext`）只作坐标，不承载结论。协议轮次为 `retrospective_replay` + 非 null 的 `protocol_ref`/`trial_id`；legacy 轮次**没有该对象**（`research_context` 为 null），轮次层 `registration_mode=legacy_unfrozen`。该对象同时写进每次 experiment 的 `params.research_context`；写回失败时该次尝试判失败，并记 `params.degraded.research_context=failed`。
错误：`404` `run not found`。

**`GET /api/explore/runs/{runID}/stream`** — SSE；`progress` 的 payload 与上面的快照**同 JSON 形状**，跑完推一帧 `complete`；`404` 同快照端点。断线只停推，不取消 run。

**`GET /api/explore/runs/{runID}/research-contexts`** — 读回这一轮**已落库**的研究坐标（V3.0 M0 消费腿；2026-12-07 新增）。

为什么读库而不是读内存快照：内存里的 run 在进程重启后就没了，而「旧 run / artifact / evidence 仍可读且明确 `legacy`/`unfrozen`」是 M0 出口 #4；`ai.experiments` 的行才是历史读面的真相源。

响应 `200`：

| 字段 | 类型 | 说明 |
|---|---|---|
| `run_id` | string | 本轮标识 |
| `count` | int | 读回的行数；`0` = 这一轮库里没有尝试行（真答案，不是读失败） |
| `experiments` | `ResearchContextView[]` | 按 `seq` 升序 |

`ResearchContextView`：`experiment_id`(int64) / `seq`(int) / `status`(string) / `state`(string) / `research_context`(object, 仅 present) / `reason`(string, 仅 invalid) / `promotable`(bool)。

**三态（不可合并）**：

| `state` | 判定 | `promotable` |
|---|---|---|
| `present` | `params.research_context` 存在且经契约 `ParseResearchContext`（严格解码 + `Validate`）通过 | `true` |
| `legacy_unfrozen` | 该键**不存在** —— 旧轮次不写坐标，这是它的合法形态 | `false` |
| `invalid` | 该键存在但解码/校验失败 —— **账本漂移**，契约原文进 `reason` | `false` |

`invalid` **不得**降级成 `legacy_unfrozen`（那会把漂移藏起来）；`legacy_unfrozen` **不得**被读成「空坐标」。
错误：`503 research_context_unavailable` —— 读面未装配，或读库失败。**不给一个看起来正常的空数组**（读失败与「这一轮没有坐标」必须可分）。

**`POST /api/explore/runs/{runID}/stop`** — 响应 `200` `{"run_id": "...", "stopping": true}`；`404`。

**`POST /api/explore/runs/{runID}/steer`** — G2 指方向。请求体 `SteerRequest`：

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `direction` | string | 是 | 人给的约束文本，≤1000 字符；空/超长 → `400` |
| `attempt_seq` | int? | 否 | 从哪张候选卡指出的方向；省略 = 卡外指方向 |

响应 `200`：`{"run_id": "...", "accepted": true, "count": <int>, "directions": [{"text": "...", "attempt_seq": <int?>, "at": "<RFC3339>"}], "applied_to": "next_attempt"}`。
只作用于**后续**尝试：方向并进后续尝试的描述（底座约束）与 `hypothesis`（落 `ai.experiments` 可查），已跑完的尝试不追溯改写。run 不存在 → `404`；run 已结束 → `409`（没有可以作用的下一次尝试）。

**`POST /api/explore/runs/{runID}/attempts/{seq}/ask`** — G3 追问。请求体 `AttemptQuestionRequest`：

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `question` | string | 是 | ≤500 字符；空/超长 → `400` |

响应 `200` `AttemptAnswerResponse`：`run_id` / `seq` / `question` / `answer` / `source`（当前恒为 `evidence`）/ `evidence`。
`evidence`：`hypothesis` / `params` / `experiment_id` / `num_trials` / `ok` / `error`（仅失败）/ `sharpe` / `verdict_probability`（仅当次尝试有裁决，缺失即未评估）/ `blocking` / `challenges`（阻断级质疑，格式「维度：消息」）。
答案只从这次尝试自身的证据拼装（错误、参数、验证器裁决），不额外调模型、不编造该次从未跑过的结果；参数按键排序保证同一输入同一段文字。run 或 attempt 不存在 → `404`；`seq` 非法 → `400`。

**`POST /api/explore/runs/{runID}/attempts/{seq}/mark`** — G4 标记。请求体 `MarkAttemptRequest`：

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `kind` | string | 是 | 仅 `derive`（派生子 run）/ `promote`（提升权重）；其他值 → `400` |
| `note` | string | 否 | 自由文本，≤2000 字符；首尾空白会被去掉 |
| `actor` | string | 否 | 标注者 |

响应 `201` `ExploreMark`：`{"id": <int64>, "run_id": "...", "attempt_seq": <int>, "kind": "<derive|promote>", "note": "...", "actor": "...", "experiment_id": <int64>, "created_at": "<RFC3339>"}`。
写面要求内存运行态里 run 与 `attempt_seq` 都存在 → 否则 `404`；台账存储未接 → `503`。**同一坐标允许重复标记**：它是流水标注，不是唯一决策，也不参与校准。

**`GET /api/explore/review/pending`** — 顶栏「待审阅 N」的上游读面（core `GET /api/review/pending` 的 `ai_explore` 源，契约归 core `openapi.yaml`）。

响应 `200`：`{"pending": <int>, "as_of": "<RFC3339>"}`。

口径：`pending` = `ai.adoption_ledger` 中 `outcome_hit IS NULL` 的行数（结果尚未回填、等待人工复盘/对账）。这是本仓唯一持久、可机器判定的待办队列；探索候选的运行态是纯内存（D10=b）且没有到台账的稳定关联键，不纳入本数——用猜测的 join 会让角标时真时假。

`0` 是可信答案（真的没有待审）；存储未接 → `503`，取数失败 → `500`，由 core 聚合层编码成 `unavailable`（UI 显示「—」），**绝不把「不知道」写成 0**。

### 1.2 Copilot（`cmd/ai/handlers_copilot.go` · `pkg/copilot`）

**`POST /api/copilot/generate`** — 请求体 `GenerateParams`：

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `description` | string | 是 | 自然语言策略描述 |
| `universe` | string | 否 | `csi300` / `csi500` / `csi800` / `all` |
| `start_date` | string | 否 | `YYYY-MM-DD` |
| `end_date` | string | 否 | `YYYY-MM-DD` |

响应 `202`：`{"job_id": "...", "status": "pending"}`。
错误：`503` `AI not configured (set AI_API_KEY and AI_API_URL)`；`400` `invalid request: <原因>`。

**`GET /api/copilot/generate/{job_id}`** — 响应 `200`：

| 字段 | 出现条件 | 说明 |
|---|---|---|
| `job_id` | 恒有 | — |
| `status` | 恒有 | 今天实际取值：`pending`（运行中）/ `sandbox_rejected` / `build_failed` / `llm_failed`。契约另预留 `generated` / `backtest_complete` / `backtest_failed`（前端白名单在消费，今天不产生） |
| `generated_code` | 非空时 | 生成的 Go 源码 |
| `build_error` | 非空时 | 给人看的失败解释（编译失败 / 闸门拦下 / 资产登记失败） |
| `strategy_name` | 非空时 | 今天恒不出现（promote 闸门拦在生产回测之外） |
| `backtest_result` | 非空时 | 今天恒不出现（同上） |
| `backtest_error` | 非空时 | 今天恒不出现（同上） |

错误：`404` `job not found`。

**`GET /api/copilot/stats`** — 响应 `200`：`{"generated": int, "buildable": int, "backtest_valid": int, "acceptance_rate": float}`。`backtest_valid` / `acceptance_rate` 结构上恒为 0（promote 闸门之后没有回测跳；不是回归，见 §2 注）。

### 1.3 Pipeline（`cmd/ai/handlers_pipeline.go` · `pkg/ai/pipeline`）

**`POST /api/pipeline/run`** — 请求体 `{"description": "<string，必填>"}`。同步执行整条流水线，响应 `200` `PipelineJobResponse`（即使某阶段失败也返回**部分结果**，不抛 5xx）：

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | string | 作业 ID |
| `status` | string | pipeline 结果状态 |
| `intent` | object? | 意图解析结果 |
| `yaml_config` | string? | 生成的策略 YAML |
| `generated_code` | string? | 生成的 Go 源码 |
| `build_error` | string? | 编译失败原因 |
| `backtest_result` | object? | 回测结果 |
| `backtest_error` | string? | 回测失败原因 |
| `started_at` | string | `2006-01-02T15:04:05Z` |
| `completed_at` | string? | 同上格式，未完成省略 |
| `duration_ms` | int64 | 耗时 |
| `logs` | string[]? | 阶段日志 |

错误：`400`（请求体非法 / `description` 疑似非 UTF-8 编码或已被错误转码 / 意图为 `custom` 但没有任何 `expression` —— 后者在生成 YAML 与回测之前判定，错误信息给出「补 `signal_expr` 或改用 expression 类意图」两条改法，并同步落在该次实验的 `params.degraded.expression`）。

**`GET /api/pipeline/jobs`** — 响应 `200`，**今天恒为 `[]`**：pipeline 任务未持久化，列表端点没有数据源（不是空指针，是明确的空数组）。
**`GET /api/pipeline/jobs/{id}`** — 响应 `200` `PipelineJobResponse`；`404` `job not found`。

**`GET /api/pipeline/experiments/count`** — 响应 `200` `{"count": <int64>}`：`ai.experiments` 的累计行数（explore 尝试 + `backtest.run` / `walk_forward_validate` 工具直调写下的行）。计数由行派生，进程重启不丢。未接计数来源时 `503`（不返回 `0` 冒充「没跑过」）；读库失败 `500`。

**`POST /api/pipeline/adoption`** — 请求体：

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `proposal_id` | string | 是 | 提案唯一标识；重复写入 → `409`（决策不可回写） |
| `actor` | string | 是 | 干预/裁决者 |
| `intervention` | string | 否 | 人改了什么（空 = 无干预直接裁决） |
| `adopted` | bool | 是 | 采纳与否；缺失 → `400`（不得默认成否决） |
| `claimed_confidence` | float | 是 | 提案方自报命中概率，必须在 `[0,1]`，否则 `400` |
| `is_holdout` | bool | 否 | `true` = 进留出对账集，永不进校准分母 |
| `outcome_hit` | bool | 否 | 结果命中与否；缺省 = 未回填（pending） |
| `result_ref` | string | 否 | 结果坐标（如 `exp:123`） |

响应 `201` 回显整条决策：`{"id": <int64>, "proposal_id": "...", "actor": "...", "intervention": "...", "adopted": <bool>, "claimed_confidence": <float>, "is_holdout": <bool>, "outcome_hit": <bool|null>, "result_ref": "..."}`；`409` 重复提案；`503` 台账未接。`outcome_hit` 非空时自动落 `resolved_at`。`is_holdout` 恒显式出现（`false` 也在），前端不靠缺省猜。

**`GET /api/pipeline/calibration`** — 响应 `200`：

```json
{
  "sample_size": 3,
  "hit_rate": 0.6667,
  "claimed_rate": 0.6,
  "calibration_error": 0.0667,
  "brier_score": 0.2267,
  "pending": 1,
  "holdout": {"sample_size": 1, "hit_rate": 1.0},
  "entries": [
    {"proposal_id": "p1", "actor": "alice", "intervention": "lookback 20->60",
     "adopted": true, "claimed_confidence": 0.6, "is_holdout": false,
     "outcome_hit": true, "result_ref": "exp:12",
     "created_at": "...", "resolved_at": "..."}
  ]
}
```

`entries` 是台账**原样快照**（含 pending 与 holdout 行，与校准分母口径不同）：汇总值不保留自由文本，快照必须保留，UI 才能把每个数字对回「哪次干预、当时声称多少」。每条决策的键名固定为 snake_case：`id / proposal_id / actor / intervention / adopted / claimed_confidence / is_holdout / outcome_hit / result_ref / created_at / resolved_at`（`outcome_hit` 与 `resolved_at` 未回填时为 `null`，键始终存在）。

口径（实现在 [`pkg/ai/adoption`](../pkg/ai/adoption)）：校准集 = 已回填结果且 `is_holdout=false` 的行；`calibration_error = |hit_rate - claimed_rate|`；`brier_score = mean((claimed_confidence - outcome)^2)`；`is_holdout=true` 的行只进 `holdout`，不参与校准；`outcome_hit` 为空的行只进 `pending`。未接台账时 `503`。

### 1.4 Tools（`cmd/ai/handlers_tools.go` · `pkg/ai/tools`）

**`GET /api/tools`** — 响应 `200`：`{"tools": ToolInfo[], "count": int}`（按 name 升序）。
`ToolInfo`：`name`(string) / `description`(string) / `parameters`(object[]，实现 `SchemaProvider` 才有) / `output_schema`(object，同上)。
**`GET /api/tools/{name}`** — 响应 `200` 单个 `ToolInfo`；错误 `404` `{"error":"...","code":"TOOL_NOT_REGISTERED"}`。
**`POST /api/tools/{name}`** — 请求体 `{"args": {<tool 参数>}}`；成功 `200` `{"result": <任意 JSON>}`。

执行的鉴权在**路由内**按工具的副作用等级判定（路由是通配 `:name`，无法用中间件表达）：

| 工具等级 | 允许角色 |
|---|---|
| read | `viewer` / `trader` / `admin` |
| write | `trader` / `admin` |
| admin（含未登记分类，fail-closed） | `admin` |

错误体统一为 `{"error": "...", "code": "<CODE>"}`：

| HTTP | code | 触发 |
|---|---|---|
| 400 | `INVALID_BODY` | 请求体不是合法 JSON / 缺 `args` 结构 |
| 400 | `INVALID_ARGS` | 工具参数校验失败（`tools.ErrInvalidArgs`） |
| 400 | `EXECUTABLE_PAYLOAD` | 入参携带可执行载荷（SQL / shell / 代码块 / 订单指令），**已在执行前拒绝**，工具未运行；另带 `tool` / `field` / `kind` / `marker`（V-02.P6） |
| 401 | `UNAUTHENTICATED` | 鉴权开启但上下文无身份 |
| 403 | `INSUFFICIENT_ROLE` | 角色不足（另带 `tool` / `effect` / `have` / `need`） |
| 404 | `TOOL_NOT_REGISTERED` | 工具名未注册 |
| 404 | `NOT_FOUND` | 请求合法但记录不存在（如 `research.profile` 无档案） |
| 503 | `auth_unavailable` | 未配置鉴权（无 `JWT_SECRET` 且未显式声明放开，见 §1.0）；工具执行 fail-closed |
| 500 | `TOOL_EXECUTION_FAILED` | 下游 / 执行错误 |

> `EXECUTABLE_PAYLOAD` 判定发生在 `Registry.Execute` 里、调用 Tool **之前**（`tools.CheckToolPayload`）：
> 命中即不执行，不是只记日志。判定只看**参数值**（字符串 / `[]string` / 嵌套 map 与数组），
> 不看参数名（参数名由工具 schema 控制）。

> 鉴权第 3 态（显式声明放开）不做 RBAC；第 2 态（`auth_unavailable`）不放行任何执行；
> 第 1 态按上表 RBAC。任何形态都不允许「没装配鉴权 ⇒ 默认放行」。

### 1.5 运维面

`GET /healthz`（存活，不碰库；`/health` 为兼容别名）/ `GET /metrics` / `GET /readyz` · `/api/readyz`（DB ping + `ai.*` 关键表；未就绪 503，`/healthz` 仍 200）。

## 2. 错误码与 fail-closed 语义

| 情况 | 返回 | 说明 |
|---|---|---|
| run 不存在 | 404 `run not found` | 与轮询端点同语义（不给"一连上就 error"的 SSE） |
| 工具未注册 | 404 | 不返回空结果 |
| 生成任务失败 | job 状态 `failed` + 原因 | 不静默重试 |
| 引擎不可用 | 5xx | 明确失败，不产出"部分结果"当成功 |
| **AI 产物未过 promote 人工闸门** | job 终态 `sandbox_rejected`，`build_error` 只给人看的解释（「编译通过并已登记资产坐标…；未过 promote 人工闸门，不进回测」）；链上那一行用 `blocked_reason=promote_gate` 说话 | **编译通过也不去跑回测**：坐标由资产服务签发（QT-32-B）也不是放行证 —— 由人 promote 才成为可执行资产。两条轴不共用一列（「编不过」≠「编过了但不许跑」）。闸门结论的真相在 `tellurion-strategy`，本仓不存第二份 |
| **资产服务不可达 / 登记被拒 / 编译作业 failed** | job 终态 `sandbox_rejected` + `build_error` 点名「资产登记失败」并带上游诊断；链上 `build_state=passed`、`blocked_reason` 留空 | **没有坐标就不算登记成功**：不把环节错误伪装成闸门拦下（否则读库的人分不清「过了没放行」与「根本没登记成」） |
| 生成链写不进去 / 没注入留痕落点 | job 终态 `sandbox_rejected` + `build_error` 点名 `ai.generation_chain` 或 `chain sink not configured` | **一条记不下来的生成 = 不做的生成**；LLM 在这一步之前不会被调用（不花钱买一份无法复查的产物） |

> **`/api/copilot/generate/{job_id}` 今天的字段实况（QT-32-A 2026-10-25；QT-32-B 2026-11-10 复核）**：`strategy_name` / `backtest_result` / `backtest_error` 与状态取值 `generated` / `backtest_complete` / `backtest_failed` **仍不会出现** —— 闸门把这条路拦在生产回测之外。它们仍是契约的一部分（`tellurion-ui:web/src/types/api.ts` 与 `api/copilot.ts` 的终态白名单在消费），**不删**。QT-32-B 已把资产坐标（`strategy_id` / `version_hash`，dsl 无 `artifact_hash`）落进 `ai.generation_chain`，但**跑回测**是 core 执行侧的一跳：填上 `backtest_result` 需要那一跳落地，不是本单的 wire 变更。同理 `/api/copilot/stats` 的 `backtest_valid` 与 `acceptance_rate` 结构上为 0 —— 这不是回归：旧实现拿硬编码策略名去 core 跑回测，那个名字从未注册过，两个字段此前也恒为 0。

**SSE 契约**：事件名 `progress` / `complete`；`progress` 的 payload 与 `GET /runs/{id}` **同 JSON 形状**（客户端复用类型）。

## 3. 幂等性与重试

- `POST /explore/runs` 每次调用创建新 run（不复用），但同 `(strategy, params, universe)` 的结果应一致（确定性由引擎保证）。
- `stop` 幂等：已停止再停返回同状态。
- `POST /tools/{name}` 是否幂等由工具自己声明（`idempotent: true/false` 写进工具契约）。

## 4. 版本与兼容

- 端点只增不删；废弃走 `deprecated` 头。
- SSE 事件形状变更 = breaking（客户端解析会崩），需同步 ui。
- 引擎 ABI 变更（abi v2）会让本仓必须跟上（QT-01 之后）。

## 5. 不提供什么（边界）

- 不做回测引擎（在 core）
- 不做数据抓取（在 data）
- 不做策略执行沙箱（在 core 的 WASM host）
- 不直连 core 表（QT-17 之后连 `pkg/storage` 都不 import）

## 6. 内部服务：构建沙箱（`cmd/buildsandbox`，2026-12-12）

- `POST /v1/exec`，body `{argv:[...], dir, env?}` → `{exit_code, stdout, stderr, timed_out}`。
  只接受 `argv[0]=="go" && argv[1]=="build"`；`dir` 与 argv 里的绝对路径必须在 `-work-root`
  （默认 `/work`）内；`-toolexec` / `-exec` / `-overlay` 拒绝；env 仅白名单
  （`GOOS/GOARCH/CGO_ENABLED/GOCACHE/GOMODCACHE/GOPATH/GOFLAGS/HOME/TMPDIR/PATH`）。
- `GET /healthz` → 200。
- 部署约束：只在 internal 网络（无出网）、只读根、`cap_drop: ALL`、`no-new-privileges`，
  与 ai-service 共享 `/work` 作业卷；**不对外发布端口**。
- 失败语义：白名单拒绝 → 400；编译失败 → 200 + `exit_code≠0`；超时 → 200 + `timed_out=true`。
