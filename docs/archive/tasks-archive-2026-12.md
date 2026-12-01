---
type: archive
status: archived
period: 2026-12
---

# TASKS 归档 — 2026-12（tellurion-agent）

> 收口任务原文、施工记录与验收输出。活跃层 `docs/TASKS.md` 只保留未完成项并以一行 `completed-YYYY-MM-DD:` 指向本文件。
> 检索索引：

| ID | 标题 | 收口日期 | commit | 证据 |
| --- | --- | --- | --- | --- |
| `AGENT-WALKFORWARD-UNDEFINED-METRICS` | walk-forward 未定义指标显式判态（不把 `null` 当 0） | 2026-12-01 | 见 `git log --grep AGENT-WALKFORWARD-UNDEFINED-METRICS` | [core 真鉴权栈验收 §6](../../../tellurion/reports/realauth-2026-12-01/summary.md) |
| `AGENT-DATA-SERVICE-TOKEN` | `DataSourceClient` 读 data 的服务凭证 | 2026-12-01 | 见 `git log --grep AGENT-DATA-SERVICE-TOKEN` | [core 真鉴权栈验收](../../../tellurion/reports/realauth-2026-12-01/summary.md) |
| `V-39 · I-V39.P1`（E-V39-1） | 只读 MCP Server 先行，写能力拒绝而非降级 | 2026-12-01 | `f201362` | [E-V39-1](../../reports/v2/E-V39-1/mutation-agent.log) |
| `V-39 · I-V39.P2`（E-V39-2） | 工具入参 schema 校验，点名字段/期望/收到 | 2026-12-01 | `c643e46` | [E-V39-2](../../reports/v2/E-V39-2/mutation-agent.log) |
| `V-39 · I-V39.P3`（E-V39-1） | capability：工具/路径/数据域/限额，越权一律拒绝 | 2026-12-01 | `ca88929` | [E-V39-1](../../reports/v2/E-V39-1/mutation-agent.log) |
| `V-39 · I-V39.P5`（E-V39-4） | 调用审计闸门 + `ai.mcp_tool_calls` 落库 | 2026-12-01 | `fabed94` | [E-V39-4](../../reports/v2/E-V39-4/mutation-agent.log) |
| `V-40 · I-V40.P1`（E-V40-2） | 技能契约 + 宿主执行入口（`pkg/ai/skill`） | 2026-12-01 | `211903e` | [E-V40-2](../../reports/v2/E-V40-2/mutation.log) |
| `V-40 · I-V40.P5`（E-V40-3） | 版本与复现指纹（skill/工具/模型/参数） | 2026-12-01 | `211903e` | [E-V40-3](../../reports/v2/E-V40-3/mutation.log) |
| `V-40 · I-V40.P6`（E-V40-4） | 技能审计 `ai.skill_runs`（成败都记） | 2026-12-01 | `e78fd59`（表/写入口）+ `211903e`（宿主侧） | [E-V40-4](../../reports/v2/E-V40-4/mutation.log) |
| `V-40 · I-V40.P2`（E-V40-1 agent 腿） | 回测请求携带 `locked_params` + 三码分类 | 2026-12-01 | `1ac6aef` | [E-V40-1](../../reports/v2/E-V40-1/mutation.log) |
| `V-40 · I-V40.P2`（E-V40-1 校验腿） | L3/L4 校验回测带锁；未声明即不发请求 | 2026-12-01 | `a2b2e4b` | [E-V40-1](../../reports/v2/E-V40-1/mutation.log) |
| `V-40 · I-V40.P2`（E-V40-1 校验腿·pipeline） | run 级锁定口径下推到校验闸门，不可校验不算通过 | 2026-12-01 | `e334b1d` | [E-V40-1](../../reports/v2/E-V40-1/mutation.log) |
| `V-41 · I-V41.P1/P2`（E-V41-1） | 辩论角色越界拒绝 + 无证据论点不计票、分歧结构化 | 2026-12-01 | `9e5c174` | [E-V41-1](../../reports/v2/E-V41-1/mutation.log) |
| `V-41 · I-V41.P3`（E-V41-2） | loop 证据门槛：未过门槛拒绝开跑并给理由 | 2026-12-01 | `9e5c174` | [E-V41-2](../../reports/v2/E-V41-2/mutation.log) |
| `V-41 · I-V41.P4/P5`（E-V41-3） | 经验库 provenance + 过期/矛盾检出 + 决策归因 | 2026-12-01 | `9e5c174` | [E-V41-3](../../reports/v2/E-V41-3/mutation.log) |
| contracts `v0.17.0` 三态迁移 | 窗口 `int→*int`、`Sentiment`/`MaxDrawdownDate` 转指针，nil 不折成 0 | 2026-12-01 | 见提交 | [mutation.log](../../reports/v2/v017-contracts-migration.log) |
| `V-41` 记忆持久化腿 | `ai.experience` + `ai.experience_decisions`；重启后过期/矛盾/归因仍成立 | 2026-12-01 | 见提交 | [E-V41-3](../../reports/v2/E-V41-3/mutation.log) |
| `V-41` 委员会生产接线 | 委员会按本轮真实产物开会；`Admission` 三态；未装配即报错 | 2026-12-01 | 见提交 | [E-V41-2](../../reports/v2/E-V41-2/mutation.log) |
| `V-29 · I-V29.P3/P6`（E-V29-2 agent 腿） | 面向使用者的错误统一「owner / 点名 / 修法」，笼统文案构造期即拒 | 2026-12-01 | 见提交 | [E-V29-2](../../reports/v2/E-V29-2/mutation.log) |

---

## 2026-12-01 收口

### V-41 委员会生产接线（`I-V41.P3`）✅ 2026-12-01

> 档 3（实现）· 来源：V-41 首切片自登记的边界「委员会结论的生产来源尚未接线」· 依赖：`pkg/ai/debate` 协议与 `pkg/ai/loop` 门槛

- **① 目标**：把交易委员会从「调用方给结论」接成生产可用——结论由本轮真实产物（回测结果引用 / 验证裁决 / 因子证据）产生；生产路径上 `Admission` 不得是「跳过」；缺证据就拒绝而不是跳过；「跳过」「拒绝」「通过」在返回值上不可互推；未装配委员会要明确报「未装配」。
- **② 上下文**：`loop.Config.Debate` 由调用方给，探索 handler 不产出结论，于是生产上 `Admit(nil)` 返回 `Passed=true, Skipped=true`，而 `Run` 只在 `!Passed` 时拒绝 ⇒ 实际等于「无委员会 ⇒ 通过」。开跑前没有任何回测/裁决/因子产物，门槛若仍放在开跑前，只能拿参数估计冒充证据或拒掉每一条新方向。
- **③ 要求**：① 委员会只读本轮**已产出**的产物坐标（`backtest:<id>` / `experiment:<id>`、`verdict:experiment:<id>`、`experiment:<id>#factors`），不能用开跑前的参数估计代替；② 必需证据（回测引用 + 验证裁决）缺任何一项 ⇒ 结论强制 `inconclusive`（「无法评估」），上层据此拒绝；③ 三态用必填字段表达（`state=passed/rejected/not_convened`），零值不属于任何一态，`Passed()` 只认显式 `passed`；④ 未装配 ⇒ `ErrCommitteeNotWired`（`Run` 一次都不跑）+ handler `Start` 503；⑤ 破坏验证「无委员会 ⇒ 通过」写回必须红。
- **④ 约束与非目标**：不改 contracts；真 walk-forward OOS 报告不在探索链路产出（需要显式 purge/embargo，工具层不代填默认值），`Docket.OOS` 只留字段与消费路径；门槛时点从「开跑前」修正为「交付前」——拒绝的是交付不是事实（`Tries` 仍保留可回查）。
- **⑤ 验收**：`go test ./pkg/ai/debate -run TestCommittee -v`（证据齐 ⇒ support；删掉回测产物 ⇒ `inconclusive` 并点名；坐标抹掉/模型自述不算证据；因子席缺席进 `Dropped`）；`go test ./pkg/ai/loop -run TestDebateGate -v`（`passed/rejected/not_convened` 三态、未装配 `ErrCommitteeNotWired`、零值不等于通过、产物被删掉判不了）；`go test ./cmd/ai -run TestExploreHandler -v`（生产状态带 `admission=passed`；未装配 503）。全量 `go test ./... -count=1`（不带 DSN）退出 0。两条破坏验证（M1 `Admit(nil)` 改回 `passed`；M2 摘掉「必需证据缺失 ⇒ inconclusive」）在临时副本先红、逐字节还原复绿，见 `reports/v2/E-V41-2/mutation.log` M4/M5。
- **⑥ 边界**：真 OOS 结论仍缺席（`Docket.OOS` 当前无人传）；因子证据不是必需证据——候选没声明因子时反方席按缺席记，因为「意图解析没抽到指标」不该冒充「证据缺失」；证据引用只保证「可回查」，不替人判断策略可不可以下注（委员会 `support` 的语义是「证据齐备、可以继续」，决策权仍在人）。

- **施工记录（2026-12-01）**：
  - `pkg/ai/debate/protocol.go`：新增 `SourceFactor` 证据来源（因子证据单列，不并进行情）。
  - `pkg/ai/debate/committee.go`：`Docket`（只收产物坐标 + 缺席说明）+ `Committee`（分析师/风控/反方三席按对应证据发言；必需证据缺席强制 `inconclusive` 并逐项点名；`Notes` 进结论理由）。
  - `pkg/ai/loop/committee.go`：`Committee` 接口 + `ErrCommitteeNotWired` + `buildDocket`（从 `Best` 的 `ExperimentID` / `Result.ID` / `Verdict` / `Intent.Indicators` 组装；拿不到坐标就不放证据，改为 Notes）。
  - `pkg/ai/loop/gate.go`：`Admission` 改必填三态 `state`（去 `passed`/`skipped` 两个 bool）；`Admit(nil)` ⇒ `not_convened` 且 `Passed()==false`。
  - `pkg/ai/loop/loop.go`：`NewController` 默认装配 `debate.Committee{}`、`WithCommittee` 可换/清空；`Run` 先查装配，跑完循环后开会并写 `Admission`；0 次尝试（开跑前被叫停）记 `not_convened` 而不是通过。
  - `cmd/ai/handlers_explore.go`：默认装配委员会、未装配 `Start` 503、状态响应带 `admission`、被拒时跳过因果叙述。
  - `docs/db-schema.md` §4：补记上一单两个判断（`createIndexRE` 放宽 `USING <method>` 的边界；`entry_ids TEXT[] + GIN` 不建子表的理由与代价）。

### V-29 错误三要素 agent 腿（`I-V29.P3/P6`）✅ 2026-12-01

> 档 3（实现）· 来源：设计 `v2-0-implementation-design.md` §V-29 与 §3 `E-V29-2` · 依赖：无（本轮只改错误出口）

- **① 目标**：agent 侧所有面向使用者的错误出口（意图解析、工具入参、技能声明、回测拒绝、委员会拒绝）统一答出三件事：① 谁的问题（用户输入 / 策略定义 / 平台配置 / 上游服务）② 具体缺什么或错在哪（点名字段或文件）③ 怎么修（下一步动作）。笼统的「参数错误」「执行失败」不算合格。
- **② 上下文**：改造前这些出口各写各的：工具入参的 `SchemaViolation` 文案不错但归属不明；`SkillSpec.Validate` 是一串 `fmt.Errorf("%w：…")`；回测拒绝把 core 的 code 原样带出却不区分责任方（`params_unlocked` 与 `locked_params_drift` 都被读成「参数错误」）；委员会拒绝是一句自由文本；意图解析还有英文 `description cannot be empty`。自由文本没法被断言，也没法被机器区分「参数错误」与「locked_params 里的 commission_rate 声明值被部署配置改掉」。
- **③ 要求**：① 三要素是结构而不是「写长一点的中文」——新增 `pkg/ai/diag.Error`，字段不导出，唯一构造入口 `New`/`WithCause` 在构造期拒绝缺要素与笼统文案；② `Validate(err)` 作为判据，裸 `fmt.Errorf` 与直接透传的上游错误同样不合格；③ 既有 `errors.Is` 分类哨兵全部保留（`Unwrap` 链上三要素与哨兵并存）；④ 破坏验证：把某一处改回「参数错误」必须红。
- **④ 约束与非目标**：不改 contracts；不新增门禁；`cmd/ai` 的 handler 级字符串错误（`direction is required` 等）不在本轮（改它要连带改 `httpserver` 响应形状）；不把「错误文案更友好」当成验收——验收只看结构断言与破坏验证。
- **⑤ 验收**：`go test ./pkg/... -run TestErrorOwnership -v` 五个出口各一条（全部走生产入口真跑：`intent.Parser.Parse` / `tools.ValidateArgs` / `SkillSpec.Validate` / `client.RunBacktest` 真 HTTP 400 / `loop.Controller.Run` 真委员会拒绝），每条断言 `diag.Validate(err)==nil` 且 owner 指向正确责任方；`pkg/ai/diag/diag_internal_test.go` 钉「三要素缺任一并笼统文案 ⇒ `Validate` 必拒」；全量 `go test ./... -count=1` 退出 0；两条破坏验证（M1 工具入参 problem 改回「参数错误」；M2 回测拒绝 problem 改回「参数错误」）在临时副本先红、逐字节还原复绿，见 `reports/v2/E-V29-2/mutation.log`。
- **⑥ 边界**：设计 §3 的 `E-V29-2` 行落点在 core `pkg/strategy`（`TestFailFast`/`TestReadableError` 仍未建），本条只交付 agent 侧腿，**该编号整体不声称通过**；`owner` 只有四类，新增类别须先改 `diag` 与判据；笼统判定是**整句精确匹配**而非包含匹配，合格文案里出现「失败」不会被误伤。

- **施工记录（2026-12-01）**：
  - `pkg/ai/diag/diag.go`（新）：`Owner` 四类 + `Error`（字段不导出）+ `New`/`WithCause`（构造期校验）+ `Validate(err)` + `vagueTexts`。
  - `pkg/ai/tools/schema.go`：`SchemaViolation` 改为 `diagnose()` 生成三要素；「工具声明的类型本包不认识」owner 改判平台配置（让调用方改入参永远改不好）。
  - `pkg/ai/intent/{parser,encoding}.go`：空描述 / 乱码 / `validate()` 内部不变量全部三要素化，编码错误保留 `ErrDescriptionEncoding` 哨兵。
  - `pkg/ai/skill/{spec,host}.go`：`SkillSpec.Validate` 十处声明期拒绝、`LockedParamError`、产物 schema 校验、`enforceToolLock`（未注册 ⇒ 平台配置；缺锁 ⇒ 策略定义）全部三要素化，哨兵不变。
  - `pkg/ai/client/backtest_rejected.go`：三个锁定码按责任方分开（`params_unlocked`/`drift` ⇒ 平台配置、`locked_params_invalid` ⇒ 策略定义）、5xx ⇒ 上游服务、其余 4xx ⇒ 用户输入；`Unwrap` 同时带三要素与分类哨兵。
  - `pkg/ai/loop/{gate,committee}.go`：`GateRejection`（策略定义 + 逐条理由 + 补证路径）、`CommitteeNotWiredError`（平台配置 + 装配动作）三要素化。
  - `docs/TASKS.md` frontmatter 与本文档索引/归档同步。

### V-41 记忆持久化腿（`I-V41.P4/P5`）✅ 2026-12-01

> 档 3（实现）· 来源：V-41 首切片后的续单「记忆要跨重启可查」· 依赖：`pkg/ai/memory` 内存实现与 `pkg/aistore` 迁移入口

- **① 目标**：把「进程内首切片」补成真库持久化——写入后重启（新连接）仍能召回；过期与矛盾在持久化后仍被检出；归因（哪条记忆影响了哪个决策）不断。
- **② 上下文**：首切片的 `memory.Store` 只有内存 map，重启即失忆；`pkg/aistore` 已有 core 式幂等迁移与 `agentOwnedTables` 豁免名单；`docs/db-schema.md` 是本仓表结构变更权威。
- **③ 要求**：① 新增 `ai.experience`（条目）与 `ai.experience_decisions`（归因）；② 准入、ID 派生、矛盾检出**复用** `pkg/ai/memory` 的导出函数，持久化实现不重写规则；③ 过期条目不出现在 `Entries`、但必须出现在 `Expired`；同 `ClaimKey` 成功与失败并存必须出现在 `Conflicts` 且双方条目都返回；④ 决策引用必须真实存在，同一决策 ID 的归属集合不可改写；⑤ 判据是「写入 → 重启（新连接池）→ 召回」三件事都成立。
- **④ 约束与非目标**：不改 contracts；过期条目**不物理删除**（它要能解释「当时为什么这么判」）；`ai.experience` 不做向量检索，不做 TTL 定时清理（过期只在召回时判定，不靠后台任务）。
- **⑤ 验收**：`TEST_DATABASE_DSN=<隔离栈> go test ./pkg/aistore -run TestExperienceStore_SurvivesRestart -v` 通过（同一用例内先写、关池、再开池召回）；过期条目进 `Expired`、两条可用条目进 `Entries` 且按时间倒序、`Conflicts` 恰一组且不含过期条目；`DecisionsFor` / `EntriesFor` 在重启后双向可查；缺 provenance / `claim_key` / 解释与「引用不存在的记忆」「改写归属」全部拒绝。两条破坏验证（持久化召回不再拆分过期 / 不再检出矛盾）在临时副本改坏即红、逐字节还原复绿，见 `reports/v2/E-V41-3/mutation.log` 持久化节。
- **⑥ 边界**：`ai.experience_decisions` 用 `TEXT[]` + GIN 而不是子表（一条决策引用个位数条目，暂无跨决策共享引用表的需求）；混合检索（向量/全文）不在本轮；`schema_test` 的索引解析放宽了一个可选的 `USING <method>`（否则 GIN 索引会被判「无法解析」）——判断内容仍是「索引只能建在 `ai.*` 上」，所有权边界未松动。

- **施工记录（2026-12-01）**：
  - `pkg/ai/memory/store.go`：抽出并导出 `ValidateEntry` / `EntryID` / `DetectConflicts` / `ValidateDecision` / `SameIDs`，内存实现改为调用它们（规则单一出处）。
  - `pkg/aistore/schema.go`：新增两张表 DDL 与索引（`(claim_key, recorded_at DESC)`、`(regime, recorded_at DESC)`、`(run_id, seq)`、GIN `entry_ids`），登记进 `Tables` 与 `agentOwnedTables`。
  - `pkg/aistore/experience.go`：`ExperienceStore` 六个方法；`Put` 复用 `memory.ValidateEntry`；`Recall` 在 Go 侧拆分过期/可用（SQL 里过滤会让「过期被排除」静默消失）；`RecordDecision` 在单事务内校验引用存在与归属一致。
  - `pkg/aistore/experience_integration_test.go`：写入 → 关池 → 新池召回；含过期、矛盾、归因与四条拒绝路径。
  - `pkg/aistore/schema_test.go`：`createIndexRE` 允许 `USING GIN`（语法放行，不放松 schema 归属判断）。

### contracts `v0.17.0` 三态迁移（AD-1…AD-11）✅ 2026-12-01

> 档 3（实现）· 来源：contracts `CHANGELOG v0.17.0` 与 `docs/API.md` §5.11 的逐字段 wire 影响表

- **① 目标**：跟随契约把「没填」与「填了 0」在 agent 侧分开——窗口参数不再代填默认值掩盖「用户没填」；`sentiment` / `max_drawdown_date` 的 nil 不再折成 0 / 零时刻。
- **② 上下文**：本仓 pin 原为 `v0.14.0`，跨 v0.15/v0.16 到 v0.17.0；agent 的同步回测 DTO 没有 `risk_free_rate` 字段，窗口参数只经 `walk_forward_validate` 工具 → `WalkForwardRequest` 一条路径下发。
- **③ 要求**：① 四个窗口字段 `int → *int`，未提供 ⇒ `nil`（线上 `null`，域类型无 `omitempty`），显式 0/负数照旧在工具层拒绝；`step_days` 仅在给了 `test_days` 时跟随其值（保持不重叠窗口）；② `MarketRegime.Sentiment` 三态透传（nil 未计算 / 0 中性），产物 JSON 在 nil 时省略键；③ `BacktestResult.MaxDrawdownDate` 转指针，响应缺键 ⇒ nil，摘要渲染为空串；④ `internal/conformance` 随语料实跑，不假设「语料变了就自动过」。
- **④ 约束与非目标**：不新增 `risk_free_rate` 字段（agent 无发送路径，新增属于功能而非迁移）；不改 contracts；不动 db-schema。
- **⑤ 验收**：`TestWalkForwardValidateTool_Execute`（缺省 ⇒ 三个 nil）/ `_PartialWindow`（只给 test ⇒ step 跟随、train 仍 nil）/ `_ZeroTrainDays`（显式 0 拒）/ `TestRunWalkForward_WindowParamsTriState`（null / 0 / 数字三态逐键）/ `TestGetMarketRegimeTool_SentimentTriState`（键省略 / 0 / 0.42）/ `TestRiskClient_DetectRegime_SentimentTriState`（响应侧同三态）/ `TestRunBacktest_MissingMaxDrawdownDateStaysNil`（缺键 ⇒ nil）；四条破坏验证（缺省代填数字 / 显式 0 放行 / sentiment 去 omitempty / 缺日期折零时刻）在临时副本改坏即红、逐字节还原复绿，见 `reports/v2/v017-contracts-migration.log`；全量 `go build ./... && go vet ./... && go test ./... -count=1 -p 1` 退出 0，`gofmt -l .` 为空，`internal/conformance` 对 v0.17.0 语料实跑通过。
- **⑥ 边界**：`risk_free_rate` 在 agent 侧**不存在发送路径**——`pkg/ai/client.BacktestRequest` 无该字段，`core` 用引擎默认口径。因此「nil = 未提供」是现状且唯一可能；若将来 UI/入口暴露该参数，必须用 `*float64` 并禁止 `> 0` 判空（否则显式 0% 会被当成「没填」）。`validate_l4.go` 的 `MinTrainDays/MinTestDays` 是本仓进程内验证器的配置（`int`，0 = 用默认 252/63），**不是 wire 字段**，故本轮不动。

- **施工记录（2026-12-01）**：
  - `pkg/ai/tools/builtin/backtest.go`：新增 `optionalIntPtr`（缺省返回 nil，不代填），与 `optionalInt` 的三态差异写在注释里。
  - `pkg/ai/tools/builtin/walkforward_tool.go`：窗口参数改指针、校验只在非 nil 时做、`step_days` 随 `test_days`。
  - `pkg/ai/tools/builtin/market_regime_tool.go`：结果 `Sentiment *float64` + `omitempty`。
  - `pkg/ai/tools/builtin/summarize_tool.go`：`formatDatePtr`，nil ⇒ 空串。
  - `pkg/ai/client/backtest_client.go`：`max_drawdown_date` 缺键 ⇒ nil（不折零时刻）。
  - 测试：`walkforward_tool_test` / `walkforward_client_test`（新增三态 wire 用例 + `iptr`）/ `risk_client_test`（新增三态响应用例 + `f64`）/ `market_regime_tool_test`（三态 JSON 用例 + `f64ptr`）/ `summarize_tool_test` / `backtest_client_test` / `http_runner_test`（`intPtr`）。
  - 断言逐条判断：窗口缺省断言从「250/60/60」改为「nil」是**契约变更**（旧断言钉住了代填默认值这一掩盖）；`min_train_days` 从 `0` 改为 `null` 也是契约变更（无 `omitempty`）；`max_drawdown_date` 断言加 nil 分支是**实现跟着类型走**；未发现「实现本来错、被契约暴露」的情况。

### V-41 · 交易委员会 agent 腿（`I-V41.P1/P2/P4/P5` + `P3`）✅ 2026-12-01

> 档 3（实现）· 来源：设计 `v2-0-implementation-design.md` §V-41 与 §3 判据 `E-V41-1/2/3` · 依赖：`I-V40.P1`（技能契约）已完成

- **① 目标**：让委员会产出**可核对**的结论而不是一段总结——每个论点必须带可追溯证据引用，没有证据的论点不进结论、不计票；分歧落成结构化条目；经验记忆可归因（能答「哪条记忆影响了哪个决策」），过期与矛盾必须报出来而不是静默取最新。
- **② 上下文**：本仓原先**没有** `pkg/ai/debate` 与 `pkg/ai/memory`；`pkg/ai/loop` 有控制器与提议者但没有记忆输入、也没有任何准入门槛。设计表登记 `E-V41-1/2/3` 三条判据「门禁未建」。
- **③ 要求**：① `debate.Role`/`Action` 用表描述「谁能说什么」，`override_risk`/`place_order`/`change_risk_limit` 在任何角色下一律越界；② `Evidence` 必须带来源类别与可回查引用 ID，`model_claim` 单列拒绝；③ `Record.Conclude` 是纯函数，`Admitted` 只含带证据且合法的论点，结论证据是它们的去重并集，双方都带证据时留 `Disagreement{Unresolved:true}`；④ `memory.Store.Put` 缺 provenance/`claim_key`/解释一律拒绝；`Recall` 把过期条目放进 `Expired`、把同 `ClaimKey` 下成功与失败并存的分组放进 `Conflicts` 且两条都返回；⑤ `RecordDecision` 拒绝引用不存在的记忆与空引用，同一决策改归属判冲突；⑥ `loop.MemoryProposer` 把召回写进假设与 `Attempt.MemoryRefs`，读不到降级为「无记忆」并留痕；⑦ `loop.DebateGate` 对无证据/角色越界/未解分歧/结论为反对拒绝开跑，理由逐条收齐；无辩论结论时 `Admission.Skipped=true`。
- **④ 约束与非目标**：不改 `contracts`；不加数据库表（经验库首个切片进程内，方法均带 `ctx` 以便将来接远端）；不让记忆改搜索结果（只影响理由与归因）；`I-V41.P6` 不新增门禁（本仓无下单/风控类工具，既有 `Classify` 对未登记工具 fail-closed 为 `admin`）。
- **⑤ 验收**：判据 `go test ./pkg/ai/debate -run TestRoles|TestProtocol -v`、`go test ./pkg/ai/memory -run TestExperienceStore -v`、`go test ./pkg/ai/loop -run TestDebateGate|TestMemoryInLoop -v` 全绿；九条破坏验证（去掉证据闸门 / 放开执行类动作 / 结论不可下当放行 / 门槛只提示不拒绝 / 门槛不复检结论内论点 / 跳过 provenance / 过期静默丢弃 / 不检出矛盾 / 归因 fail-open）在临时副本改坏即红、逐字节还原复绿，SHA256 前后一致，见 `reports/v2/E-V41-{1,2,3}/mutation.log`；全量 `go build ./... && go vet ./... && go test ./... -count=1 -p 1` 退出 0，`gofmt -l .` 为空。
- **⑥ 边界**：委员会结论的生产来源尚未接线（handler 还不产出结论，生产路径上 `Admission.Skipped=true` 可见）；经验库持久化需按 `docs/db-schema.md` 流程加 `ai.experiences` 表；`I-V41.P6` 的 tools 腿留给「登记下单类工具」那一刻（重开条件见 `reports/v2/COVERAGE.d/v41-debate-memory.md`）。

- **施工记录（2026-12-01，提交 `9e5c174` 入口 + `2990692` 门槛复检）**：
  - `pkg/ai/debate/roles.go`：`Role`（analyst/risk/adversary/chair）× `Action` 表；`executionActions` 是「任何角色都不许」的全局禁表；`Authorize` 先判未知角色、再判执行类动作、最后判角色权限，越界一律 `*RoleViolation`（可 `errors.Is` 到 `ErrRoleOutOfBounds`，理由点名角色与动作）。
  - `pkg/ai/debate/protocol.go`：`Evidence`（来源类别 + 引用 ID + 可选摘要）、`Argument`、`Record.Admit`（顺序：空论点 → 立场 → 角色/动作 → 证据）、`Record.Conclude`（纯函数；`Dropped` 逐条记原因；证据去重定序；平票与无准入一律 `inconclusive`；双方都有证据记 `Unresolved` 分歧）。
  - `pkg/ai/memory/store.go`：`Entry`（`ClaimKey`/`Regime`/`Outcome`/`Explanation`/`Provenance`/`ValidUntil`）、`Store.Put`/`Recall`/`Conflicts`/`RecordDecision`/`DecisionsFor`/`EntriesFor`；条目 ID 由内容派生，重复写入不产生两条。
  - `pkg/ai/loop/proposer.go`：`MemoryRecall`/`MemoryAttribution` 接口 + `MemoryProposer`（召回、矛盾点名、读不到降级留痕）。
  - `pkg/ai/loop/gate.go`：`Admission`/`GateRejection`/`DebateGate`。
  - `pkg/ai/loop/loop.go`：`Config.Debate` 进门前判定、`RunResult.Admission` 记准入结果、`Attempt.MemoryRefs` 记记忆坐标、归因写失败即停。
  - 测试：`pkg/ai/debate/{roles,protocol}_test.go`、`pkg/ai/memory/store_test.go`、`pkg/ai/loop/{gate,memory}_test.go`；破坏验证用临时副本（非 worktree，因新文件未提交）逐条改坏/还原，日志见三份 `mutation.log`。
  - 收口后自审补一条（提交 `2990692`）：`DebateGate` 原先只信 `Conclusion.Admitted` 字段，结论若由 JSON 解出（不经 `Record.Conclude`）就能夹带无证据论点。现改为逐条复检（`Argument.Validate`，与 `Record.Admit` 同一套规则），不合格即拒绝开跑；新增用例 `TestDebateGate/手搓的结论不能夹带无证据论点` 与对应破坏验证 M3。
  - 台账侧修一处真实漂移：登记文件里 `reports/v2/E-V41-1/mutation.log` 这类写法会让 `internal/repoguard` 的 R-F（同一 E-ID 在一份文件里只能登记一次）报红，改用 `E-V41-{1}` 花括号引用后复绿。这不是测试噪音 —— 它正是「同一 E-ID 被重复登记」的守卫在工作。

### `AGENT-DATA-SERVICE-TOKEN` · `DataSourceClient` 读 data-service 的服务凭证 [P1] ✅ 2026-12-01

> 档 3（实现）· 来源：core `CORE-S1-UNATTENDED-AUTH-PATH` 的前置缺口（真鉴权栈冷启动实测 401）· 顺序 2-1 · 依赖：data-service 读面鉴权已上线

- **① 目标**：让 agent 的只读数据客户端在**真鉴权**（第 1 态）下也能读 data-service，使「无人干预」通路不断在「指数别名 → 成分股」「lookback 日历」这两步；同时保证未配 token 的开放态行为逐字节不变。
- **② 上下文**：`pkg/ai/tools/builtin/datafetch.go` 的 `DataSourceClient` 原先只有 `baseURL` + `*http.Client`，`doGet` 不带任何凭证；data-service 的三条读面（`GET /index/{code}/constituents`、`GET /api/v1/trading/calendar`、`GET /ohlcv/{symbol}`）在 `internal/httpapi/policy.go` 里登记为 `service|viewer|trader|admin` 必居其一，因此 data 配了 `JWT_SECRET` 后 agent 全是 401。agent 是无人干预调用方，没有入站用户 JWT 可转发，只能用自己的服务身份（`sub=service:agent`，`role=service`）。既有先例：`pkg/ai/client` 的 `WithServiceToken`（`AGENT-CORE-BACKTEST-SERVICE-TOKEN`）。
- **③ 要求**：① 客户端加凭证能力，构造函数保持向后兼容（可变选项，既有两参调用不破）；② 只在有值时发 `Authorization: Bearer`，空值/纯空白一律不发头；③ 配置键 `data_service.token` 落 `config/ai-service.yaml`（恒空占位），env 覆盖名 `DATA_SERVICE_TOKEN`；④ 两处构造点（`cmd/ai/main.go`、`cmd/ai/builders.go`）都注入；⑤ 空值时启动打一条 WARN 点名「真鉴权栈会 401」，不静默。
- **④ 约束与非目标**：不在本仓做「从入站请求转发 JWT」（无人干预场景本就没有入站 JWT）；不改 data-service 的档位（它是 policy 的所有者）；不做服务发现、不做 token 轮换/刷新；不把 token 写进仓库任何文件（含 `.env`）。
- **⑤ 验收**：① 单测两条：配了 token ⇒ 三条读面都带 `Bearer <token>`；空值与纯空白 ⇒ 不发 `Authorization`；② 破坏验证：注释掉设头那一行 ⇒ 用例如实报 `expected "Bearer svc-agent" actual ""`，逐字节还原后复绿；③ 真栈：`tellurion-realauth`（第 1 态）下 explore 3 轮无一条因 401 失败，`ai.experiments` 落 6 条 attempt（4 completed / 2 invalid / 0 环境失败）。
- **⑥ 边界**：凭证签发归 core（`tools/issue_service_token.go`）；身份拆分口径归 core（`service:core` vs `service:agent` 不共用一个值）；本仓只管「消费 `DATA_SERVICE_TOKEN` 并在只读面上带头」。

- **施工记录（2026-12-01，提交 `d7f271f`）**：
  - `pkg/ai/tools/builtin/datafetch.go`：`DataSourceClient` 增 `token` 字段与 `DataSourceOption` / `WithServiceToken`；构造函数改为 `NewDataSourceClient(baseURL, hc, opts ...DataSourceOption)`（两参调用零改动）；`doGet` 在 `c.token != ""` 时设头；删除注释里「与成分股读取同一条**匿名只读通道**」的过期口径，改为「配了 token 就带 Authorization；空 token 不发头，仅开放态可用」。
  - `cmd/ai/main.go`：读 `data_service.token`，经 `WithServiceToken` 注入给 `poolResolver` 与 `lookback` 日历读面共用的那个 `dataClient`；空值时 `logger.Warn()` 点名 `DATA_SERVICE_TOKEN`。
  - `cmd/ai/builders.go`：Group 3（Data fetch 工具）的 `dataClient` 同样注入。
  - `cmd/ai/lifecycle.go`：`v.BindEnv("data_service.token", "DATA_SERVICE_TOKEN")`。
  - `config/ai-service.yaml`：新增 `data_service.token: ""` 与 env 对照表一行；注释写明「入库文件恒为空，部署经 env 注入」。
  - `pkg/ai/tools/builtin/datafetch_test.go`：测试桩记录 `lastAuth`；新增 `TestDataSourceClient_SendsServiceToken`（成分股 / 日历 / OHLCV 三条读面都带头）与 `TestDataSourceClient_EmptyTokenSendsNoAuthorization`（空值、纯空白都不发头）。
  - 破坏验证：把 `if c.token != "" { req.Header.Set(...) }` 临时改成 `&& false` ⇒ `TestDataSourceClient_SendsServiceToken` 红（`expected "Bearer svc-agent" actual ""`）；还原后 `go build ./...`、`go vet ./cmd/ai ./pkg/ai/tools/builtin`、相关单测全绿。
  - 真栈证据：`tellurion-realauth`（独立 project/端口/卷/库，`JWT_SECRET` 在岗）3 轮 explore（csi300，2026-10-01..11-13，`max_tries=2`）→ 6 条 attempt：4 completed、2 invalid（`type="custom"` YAML 不支持、`zero_trades`）、**0 环境失败**；`ai.ai_costs` 8 calls / prompt 3,126 / completion 13,684 / $0.016303。明细见 core 仓 `reports/realauth-2026-12-01/summary.md`。

### `AGENT-WALKFORWARD-UNDEFINED-METRICS` · walk-forward 未定义指标显式判态（不把 `null` 当 0） [P1] ✅ 2026-12-01

> 档 3（实现）· 来源：core `CORE-WALKFORWARD-REPORT-NONFINITE` 的消费端半边（主任 2026-12-01 裁决：`null` 必须显式映射「未定义」）· 顺序 2-3 · 依赖：contracts `2fb395f`

- **① 目标**：agent 读到 walk-forward 报告里的 `null` 时，必须把它当「指标未定义」处理，不得落成 `0` 再当数值用——L4 门不得用伪造的「零衰减」或「零 OOS Sharpe」给出结论；同时把 `undefined_metrics` 透传给上层摘要，便于 UI 显示「未定义」。
- **② 上下文**：contracts `2fb395f` 已把非有限值导出为 `null` 并在同一对象上附 `undefined_metrics`。但 `domain.WalkForwardReport` 的浮点字段在 JSON 解码时遇到 `null` 是**无操作**（保持 `0`），于是 agent 侧 `AvgDegradation=0` ⇒ `gap=1-0=1` ⇒ 被误判 `sharpe_gap_exceeded`，`OOSvsTrain=0` 也会被当成真实数值展示；这与「伪造数值」等价。原实现只有 `math.IsNaN` 兜同进程直连场景，对线上 `null` 无效。
- **③ 要求**：① `walkForwardSummary` / `windowSummary` 增 `UndefinedMetrics []domain.UndefinedMetric` 并逐窗透传；② L4 gate 在 `avg_degradation` 或 `avg_test_sharpe` 未定义时显式 `Passed=false`，`Reason` 写成 `not enough defined metrics to judge: <metric>: <reason>`，不再输出基于 0 的数值结论；③ 保留原有 NaN 直连口径（进程内 NaN 仍走 `gap=1.0`、`reason` 不变），只让「显式清单」走新分支；④ 用例按线上形状（`null` + 清单）用 `encoding/json` 解码后断言。
- **④ 约束与非目标**：不在本仓改写字段名或对外契约（归 contracts）；不改 L4 阈值常量；不给 `null` 补任何默认数值；不改引擎侧「什么时候产生 NaN」的语义。
- **⑤ 验收**：① `go test ./pkg/ai/tools/builtin/ ./cmd/ai/` 全绿；② 新增 `TestSummarizeWalkForwardReport_UndefinedMetricsExplicit` 断言 `Passed=false`、`Reason` 含 `not enough defined metrics`、清单同时出现在摘要与窗口；③ 既有 `TestSummarizeWalkForwardReport_L4GateDecision_NaNDegradation` 保持绿（旧口径不被顺手改掉）。
- **⑥ 边界**：未定义态的渲染文案（UI 显示「未定义」而非 0）归 `tellurion-ui`；对外契约归 `tellurion-contracts`；本条只做消费端判态与透传。

- **施工记录（2026-12-01）**：
  - `go.mod` / `go.sum`：`tellurion-contracts` 升到 `v0.10.1-0.20261130194245-2fb395f6acee`（拿 `MarshalJSON` 与 `UndefinedMetric`）。
  - `pkg/ai/tools/builtin/walkforward_tool.go`：两个摘要结构加 `UndefinedMetrics`；gate 改为 `avgDegradedUndefined` / `oosUndefined` 先判清单，未定义时 `Passed=false` 且 `reason` 点名指标与成因；新增 `hasUndefinedMetric` / `undefinedReason` 两个小辅助；`math` 保留用于进程内 NaN 直连。
  - `pkg/ai/tools/builtin/walkforward_tool_test.go`：新增 `TestSummarizeWalkForwardReport_UndefinedMetricsExplicit`（线上形状：`avg_degradation: null` + `undefined_metrics` + 窗口 `oos_vs_train: null` 带自己的清单），断言不把 `null` 当 0。
  - 门禁：`go build ./...`、`go vet ./...`、`go test ./pkg/ai/tools/builtin/ ./cmd/ai/` 全绿。
  - 运行时证据：core 仓 `reports/realauth-2026-12-01/summary.md` §6（三形状 `200` 且 body 非空，`avg_degradation=null` + 清单，`windows[0].oos_vs_train=null`）。


---

## 2026-12-01 收口 · V-39 MCP 面（I-V39.P1/P2/P3/P5）

> 来源：v2.0 施工设计 `tellurion-docs:docs/design/v2-0-implementation-design.md` §V-39（`I-V39.P1~P6`）；本轮按矩阵排查补 `E-V39-1` / `E-V39-2` / `E-V39-4` 三条门禁。此前实测本仓**没有** `pkg/ai/mcp`，四条都是「门禁未建、不得声称通过」。`I-V39.P4`（`E-V39-3`）落点在 kit/core，按 `AGENT-V2-W5-MCP-SANDBOX-NETWORK-DECLARATION` ⏸ 挂起（见活跃层）。

### `V-39 · I-V39.P1` · 只读 MCP Server 先行 [P1] ✅ 2026-12-01（`f201362`）

- **① 目标**：协议栈未选型前，先定「暴露面 + 拒绝语义 + 留证」三件不随协议变的事，写 Server 不启用。
- **② 落点**：`pkg/ai/mcp/server.go`（`NewReadOnlyServer` / `ListTools` / `CallTool` / `Declaration`），`pkg/ai/mcp/server_test.go`；`docs/ARCHITECTURE.md` 组件表与 `docs/dataflow.md` 补 MCP 只读链路。
- **③ 判据**：`go test ./pkg/ai/mcp -run TestReadOnlyServer -v`（12 子用例全绿）。
- **④ 裁决与约束**：判定顺序为「主体存在 → 工具注册 → 副作用等级 → 白名单 → 路径/数据域 → 限额+执行+审计」，每步拒绝都落一行审计；写工具返回 `ErrWriteUnsupported`（**拒绝，不降级成只读执行**），越权返回 `ErrCapabilityDenied`，两者可区分；`Declaration{Read:true,Write:false}` 与运行时一致（同一条判据的两半）。传输层、JSON-RPC 帧、写 Server 均不在本轮范围。
- **⑤ 证据**：`reports/v2/E-V39-1/mutation-agent.log`（去掉写闸门 ⇒ `TestReadOnlyServer` 红，`MUTATION_B_EXIT=1`；还原 `RESTORED_B_EXIT=0`）。

### `V-39 · I-V39.P2` · 工具入参 schema 校验 [P1] ✅ 2026-12-01（`c643e46`）

- **① 目标**：让「非法入参」在 `Registry.Execute`（唯一执行入口）里被结构性拒绝，并且错误能说出是哪一字段、期望什么、收到什么。
- **② 落点**：`pkg/ai/tools/schema.go`（`ValidateArgs` + `*SchemaViolation`，`Unwrap → ErrInvalidArgs`）、`pkg/ai/tools/registry.go`（载荷检测之后、`Execute` 之前接线）、`pkg/ai/tools/schema_test.go`；存量夹具按契约补入参（`payload_test.go: probeSchema`、`tools_test.go` 两条 Execute 用例），断言未放宽。
- **③ 判据**：`go test ./pkg/ai/tools -run TestSchemaValidation -v`（10 子用例全绿；每条拒绝都断言工具调用计数 0）。
- **④ 裁决与约束**：拒绝式——必填缺失 / 类型不符 / 未知字段 / Tool 声明了不支持的 schema 类型，四种都拒；数字按值判型（JSON 的 `float64` 与进程内 `int` 互认，`int` 额外要求无小数），避免「HTTP 传 20 与进程内传 20 结论不同」；不做完备语义校验（那是各 Tool 的事）。
- **⑤ 证据**：`reports/v2/E-V39-2/mutation-agent.log`（`ValidateArgs` 首行 `return nil` ⇒ 红，`MUTATION_A_EXIT=1`；还原 `RESTORED_A_EXIT=0`）。

### `V-39 · I-V39.P3` · capability（新增模型）✅ 2026-12-01（`ca88929`）

- **① 目标**：回答「主体进来之后能动哪些工具 / 路径 / 数据域」，与 kit `authz`（主体鉴权）正交，不改造 `kit/authz`。
- **② 落点**：`pkg/ai/mcp/capability.go`（`Capability{Name,Tools,Paths,DataScopes,MaxCallsPerMin}` / `Denial` / `CheckTool` / `CheckPath` / `CheckDataScope` / `CheckArgs`），`pkg/ai/mcp/capability_test.go`。
- **③ 判据**：`go test ./pkg/ai/mcp -run TestCapability -v`（9 子用例全绿）。
- **④ 裁决与约束**：fail-closed——空白名单等于全拒；路径先 `Clean` 再做**目录边界**前缀比较（`/srv/data-evil` 不算在 `/srv/data` 内），相对路径一律拒；越权的正确结果是拒绝，不退化成「按只读放行」；拒绝记录带 `Kind/Field/Subject/Allowed`，排障不需要翻配置。
- **⑤ 证据**：`reports/v2/E-V39-1/mutation-agent.log`（`CheckTool` 恒放行 ⇒ 红，`MUTATION_C_EXIT=1`；还原 `RESTORED_C_EXIT=0`）。

### `V-39 · I-V39.P5` · 审计与限额 [P1] ✅ 2026-12-01（`fabed94`）

- **① 目标**：每次 MCP 调用尝试都留一条审计，**调用失败不丢审计**；超限阻断同样留证；审计写不进去时本次结果不算交付。
- **② 落点**：`pkg/ai/mcp_audit.go`（`AuditGate.Call/Record`、`DigestArgs`、`ErrMCPAuditUnavailable` / `ErrMCPQuotaExceeded`）、`pkg/ai/mcp_audit_test.go`；`pkg/aistore/mcp_audit.go` + `schema.go` 新增自持表 `ai.mcp_tool_calls`（登记 `agentOwnedTables`）、真库腿 `mcp_audit_integration_test.go`；`docs/db-schema.md` 同步。
- **③ 判据**：`go test ./pkg/ai -run TestMCPAudit -v`（8 子用例全绿）；真库腿 `TEST_DATABASE_DSN=postgres://postgres:postgres@127.0.0.1:15432/tellurion?sslmode=disable go test ./pkg/aistore -run TestStore_RecordMCPToolCall_Integration -v`（隔离栈 `tellurion-next-pg-1` 实跑 PASS）。
- **④ 裁决与约束**：`outcome` 是闭合词表（`ok｜error｜denied｜unsupported｜quota_rejected`），Go 侧先判再写库，不把 CHECK 违例丢给调用方；只落入参 SHA-256 摘要（不可 JSON 化的值标 `<unhashable>`，不伪造哈希）；限额用 `pkg/ai.Limiter` 的 token bucket（burst = 每分钟配额），超限在到达工具前阻断。
- **⑤ 证据**：`reports/v2/E-V39-4/mutation-agent.log`（调用失败时提前 return 跳过审计 ⇒ 红，`MUTATION_D_EXIT=1`；还原 `RESTORED_D_EXIT=0`）；真库表结构实测见同文件。

### `V-40 · I-V40.P1` · 技能契约与宿主执行入口 ✅ 2026-12-01（`211903e`）

- **① 目标**：把「正确调用回测/诊断」固化成不可偷改的声明式契约：调用方只能给允许变化的输入，覆盖锁定参数即失败；Skill 不承载计算，执行仍走既有闸门；产物缺字段即失败。
- **② 落点**：`pkg/ai/skill/spec.go`（`SkillSpec` / `Validate` / `composeArgs` / 产物类型校验）、`pkg/ai/skill/run.go`（`SkillRun` / `LockedParamError`）、`pkg/ai/skill/host.go`（`Host.Invoke` 的执行顺序与拒绝语义）；`pkg/ai/tools/schema.go` 增 `KnownParamType`（技能声明复用同一套入参类型词汇）；`docs/dataflow.md` / `docs/ARCHITECTURE.md` 同步。
- **③ 判据**：`go test ./pkg/ai/skill -run TestSkillSpec -v`（11 子用例）与 `-run TestSkillRunHost -v`（14 子用例）全绿；覆盖锁定参数时断言**工具调用计数 0**（先断言没执行，再断言错误）。
- **④ 裁决与约束**：契约是**仓内契约**，不带跨仓 wire 语义 —— contracts 无 `SkillSpec`/`SkillRun`，core 入口不收 `locked_params`（`I-V40.P2` ⏸），analytics 无 `SkillReport`（`I-V40.P4` ⏸）。绑定未登记/管理级工具在声明期拒绝（`tools.Classify` 的 fail-closed 口径不外扩成放行）。执行只经 `tools.Registry.Execute`，因此载荷闸门与入参 schema 原样生效（有用例断言载荷命中时工具未执行）。
- **⑤ 证据**：`reports/v2/E-V40-2/mutation.log`（去掉产物 schema 校验 ⇒ 红，还原复绿，前后 SHA256 逐字节一致）。

### `V-40 · I-V40.P5` · 版本与复现 ✅ 2026-12-01（`211903e`）

- **① 目标**：Skill 版本与结果绑定，同输入重复调用一致；缺版本坐标时不可复现。
- **② 落点**：`pkg/ai/skill/version.go`（`BuildRepro` / `Repro` / `canonicalHash` / `digestOf`）；`pkg/ai/skill/version_test.go`。
- **③ 判据**：`go test ./pkg/ai/skill -run TestSkillRepro -v`（7 子用例：同输入同指纹、字典序无关、输入/锁定参数/模型版本变化都改指纹、缺坐标报 `ErrNotReproducible`、金标向量固定）。
- **④ 裁决与约束**：指纹覆盖 skill/版本/工具/模型/参数摘要，参数按 JSON 键序规范化；缺任一坐标返回错误而不是凑一个哈希（一份没有坐标的哈希看起来像证据，实际无法重跑）。`E-V40-3` 的**宿主腿**（orch 队列重试/告警）未覆盖，登记在 `AGENT-V2-W5-SKILL-HOST-ORCH` ⏸。
- **⑤ 证据**：`reports/v2/E-V40-3/mutation.log`（指纹去掉模型版本 ⇒ 红，还原复绿，前后 SHA256 逐字节一致）。

### `V-40 · I-V40.P6` · 技能审计 ✅ 2026-12-01（`e78fd59` 表与写入口 + `211903e` 宿主侧）

- **① 目标**：技能调用的输入/产物/工具/数据版本/模型版本可追溯；审计缺失时结果不算交付。
- **② 落点**：`pkg/aistore/skill_audit.go`（`SkillRunRecord` / `RecordSkillRun` / outcome 词表）、`pkg/aistore/schema.go` 新增自持表 `ai.skill_runs`（登记 `agentOwnedTables`）、真库腿 `skill_audit_integration_test.go`；`pkg/ai/skill/host.go` 的 `writeRecord`；`docs/db-schema.md` 同步。
- **③ 判据**：`go test ./pkg/aistore -run TestSkillAudit -v` 与 `-run TestStore_RecordSkillRun_Integration -v`（`TEST_DATABASE_DSN=postgres://postgres:postgres@127.0.0.1:15432/tellurion?sslmode=disable`，隔离栈 `tellurion-next-pg-1` 实跑 PASS）；`go test ./pkg/ai/skill -run TestSkillRunHost -v` 覆盖「拒绝路径也留证」「审计写不进去结果不交付」。
- **④ 裁决与约束**：outcome 闭合词表（`ok｜error｜rejected｜spec_invalid｜output_invalid`），Go 侧先判再写库；只落摘要与版本坐标，不落原文；`tool` 是**绑定**执行体（被拒绝时也记），不是成功调用流水；`data_version` 空 = 未登记；摘要列用 `VARCHAR(64)`（`CHAR` 会把空串补成空格，形成「有摘要无内容」的假证据）。
- **⑤ 证据**：`reports/v2/E-V40-4/mutation.log`（调用失败时提前 return 跳过审计 ⇒ 红，还原复绿，前后 SHA256 逐字节一致）。

### `V-40 · I-V40.P2` · 回测参数锁（agent 腿）✅ 2026-12-01（`1ac6aef`）

- **① 目标**：core 的回测入口强制 `locked_params`（不带 ⇒ 400 `params_unlocked`；锁定值 ≠ 实际生效值 ⇒ 400 `locked_params_drift`；未知键/缺项 ⇒ 400 `locked_params_invalid`）之后，agent 侧必须「产生并携带」锁，并让三种码可分类。
- **② 落点**：`pkg/ai/client`（`LockedParams` wire 类型 + `BacktestRequest.LockedParams`；`backtest_rejected.go` 三码分流与 `Retryable()`）；`pkg/ai/tools/lock.go`（`LockedParamKeysProvider`）；`pkg/ai/tools/builtin`（`backtest.run` 7 参数、`lockedParamKeys`、`requireLockedParams` 不代填、`LockedBacktestRunner`）；`pkg/ai/skill/host.go`（`enforceToolLock` + `ErrSkillUnlocked`）；`cmd/ai/http_runner.go`（`RunBacktestWithLockedParams`）。
- **③ 判据**：`go test ./pkg/ai/tools/builtin -run 'TestBacktestTool_(LockedParamKeys|RejectsWithoutLockedParams|RejectsRunnerWithoutLockSupport)|TestBacktestSkill_|TestBacktestTool_Execute_HappyPath' -v`、`go test ./pkg/ai/client -run 'TestRunBacktest_(LockedParamsRejections|SendsLockedParams|UnknownRejectionCode|ServerErrorIsRetryable)' -v` 全绿。
- **④ 裁决与约束**：锁值**唯一来源**是 `SkillSpec.LockedParams`，工具层与 client 都不代填默认值；技能没声明锁 ⇒ 宿主在执行前以 `ErrSkillUnlocked` 拒绝（审计 `spec_invalid`），请求不发出；只实现 `contracts.BacktestRunner` 的执行体 fail-closed（`contracts` 是冻结面，不为锁改签名）；三码互不混淆，`locked_params_drift` 的 `Retryable()==false`，**不得静默重试**（语义是锁被覆盖 / 部署口径漂移）；5xx 仍可重试。
- **⑤ 证据**：`reports/v2/E-V40-1/mutation.log`（三条破坏：锁值不下发 / 跳过锁定声明检查 / drift 并进 invalid ⇒ 各红，还原复绿，前后 SHA256 逐字节一致）。core 腿的闸门由 `tellurion` 仓 `TestLockedParams` 负责，本仓不合并声称。

### `V-40 · I-V40.P2` · 校验回测带锁（agent 校验腿）✅ 2026-12-01（`a2b2e4b`）

- **① 目标**：L3/L4 公式校验自己发起的回测也必须带 `locked_params`（不带就是稳定 400 `params_unlocked`，等于把 agent 的自检回路关掉）；锁值来源由主任裁决为**被校验对象的声明**（策略产物 / `SkillSpec.LockedParams`），不是工具层默认值，也不是校验器自编值。
- **② 落点**：`pkg/ai/agents/validate_lock.go`（`RequiredLockedParamKeys`、`resolveLockDeclaration`，三键取值逐项从声明解析并点名缺项）；`pkg/ai/agents/validate.go`（`ValidateWithDeclaration` + `ValidationResult.LockStatus/LockedParams/LockIssues`；L3 请求带锁、drift/缺声明分支）；`pkg/ai/agents/validate_l4.go`（`LockedBacktestRunner`、`httpBacktestRunner.RunBacktestWithLockedParams`，`runWalkForward` 逐窗口走带锁入口）；`pkg/ai/agents/validate_locked_params_test.go`。
- **③ 判据**：`go test ./pkg/ai/agents -run 'TestValidate.*LockedParams' -v`（7 个用例 / 8 子用例全绿）：有声明 ⇒ httptest 报文体 `locked_params` 三键与声明逐项相等、`LockStatus=locked`；没声明/只声明一部分 ⇒ 回测调用计数 **0**、`LockStatus=unverifiable`、`Errors` 点名缺失键；drift ⇒ `errors.Is(err, ErrLockedParamsDrift)`、`Retryable()==false`、计数 1、`LockStatus=drift` 且进 `Errors` 不进 `Warnings`；L4 每窗口带锁，只实现 `BacktestRunner` 的执行体 fail-closed。
- **④ 裁决与约束**：`Validate` 仍是兼容入口，内部按「没有声明」处理 —— 因此 level ≥ L3 时不再发无锁请求，而是给出「无法校验」结论；要真跑回测校验必须用 `ValidateWithDeclaration` 给出对象声明。校验器不代填默认值（那会让「锁定」变成自述，并掩盖策略未声明口径这件事）。声明不完整属于**校验报告结论**，不当作工具错误吞掉，也不降级成 warning。L3 判过 unverifiable/drift 后 L4 不再重跑同一个坏口径。
- **⑤ 证据**：`reports/v2/E-V40-1/mutation.log`（校验腿四条破坏：L3 请求不带锁 / 跳过缺声明闸门 / drift 降级成 warning / L4 走无锁入口 ⇒ 各红，还原复绿，前后 SHA256 逐字节一致）。core 侧闸门产出仍由 `tellurion` 仓负责，本仓不合并声称。

### `V-40 · I-V40.P2` · 校验口径下推到 pipeline（连带影响收口）✅ 2026-12-01（`e334b1d`）

- **① 目标**：上一版把「没有声明 ⇒ 不发请求」落在 agents 后，`pipeline.validateFactors` 对**所有**没有声明的策略都得到「无法校验」，L3/L4 永久不再执行 —— 这是以「符合口径」的名义把验证阶段关掉。本条把 run 级口径接上，并让「不可校验」明确**不算通过**。
- **② 落点**：`pkg/ai/agents/validate.go`（`ValidateGeneWithDeclaration`，`ValidateGene` 委托 nil 保持兼容）；`pkg/ai/pipeline/discovery.go`（`DiscoveryConfig.LockedParams` 作为 run 级显式口径、`DiscoveryResult.LockedParams`/`Unverifiable`、`validateFactors` 闸门与 `lockGateMessage`）；`pkg/ai/pipeline/discovery_locked_params_test.go`。
- **③ 判据**：`go test ./pkg/ai/pipeline -run 'TestDiscovery(ValidateFactors|Run_RecordsLockedParams)' -v`（6 个用例全绿）：有 run 级声明 ⇒ L3/L4 每次回测请求都带 `locked_params` 且三键逐项相等；无声明 ⇒ 请求计数 0、`validated=0`、`unverifiable=1`，错误点名三键与 `DiscoveryConfig.LockedParams`；没有回测客户端 ⇒ 同样不算通过（旧行为下 L3 跳过回测却 `Passed=true`）；drift ⇒ 不算通过、不重试；产物记录本次口径且不与配置共享底层 map。
- **④ 裁决与约束**：声明只来自 run 级配置，用户没配就是没配，代码不补默认值；`level ≥ L3` 的校验必须 `LockStatus==locked` 才算通过，`unverifiable`/`drift`/未执行回测一律 rejected 并把原因写进 `DiscoveryResult.Errors`；`DiscoveryResult.Unverifiable` 只统计「口径不可校验」，drift 单列而不并进。
- **⑤ 证据**：`reports/v2/E-V40-1/mutation.log`（pipeline 腿三条破坏：不可校验当通过 / 丢 run 级声明 / 产物不记口径 ⇒ 各红，还原复绿，前后 SHA256 逐字节一致）。

### `AGENT-V2-V40-EXPLORE-LOCKED-PARAMS` · 无人干预探索没有 `locked_params` 声明面 ✅ 2026-12-01（`c2f9ca7` + `847171a` + `44b4abc`）

- **① 判定（原文）**：core 自 `754cfd9` 起对 `POST /api/backtest` 强制 `locked_params`（缺块 ⇒ 400 `params_unlocked`，不执行、不落库）。本仓探索链路 `handler → loop → pipeline.runBacktest → HTTPBacktestRunner.RunBacktestWithParams` **没有任何锁声明面**：`pkg/ai/loop`、`pkg/ai/pipeline`、`config/ai-service.yaml` 里都搜不到锁相关字段，YAML 的 `backtest:` 段只有 `commission_rate` / `slippage_rate`，没有 `fill_timing`。于是本金修好之后，无人干预探索的第一次回测就换成 `params_unlocked` —— 链路仍然一步都跑不下去。
- **② 修复前证据**：`ai.experiments` 10（run `f32af4fa`）：`initial_capital 必填…得到 0`；11/12/13/14（run `94b605e1` / `b527e832` / `c70bec66` / `e089ff8a`，镜像按 `d7df2e3` 等构建）：全部 `failed`，错误换成 `params_unlocked`。出网体取证：`"initial_capital":1000000` 在、锁不在。同栈 core 探针：带锁不带本金 ⇒ 400 本金；带锁 + 1e6 ⇒ 200 到终态 `invalid`（三值 `next_open`/`0.001`/`0.0003` 被接受）⇒ core 无问题。
- **③ 裁决（候选 A）**：主任裁定 **A：YAML 即策略产物声明面**。`pkg/ai/yaml` 的 `backtest` 段补 `fill_timing`；生成器把它**显式写进 YAML**（与 AD-3 本金同形：是一份写在产物里、人能审阅的声明，不是出网前的兜底）。锁真正下发的是由它**派生**出来的那份（`LockDeclaration`），不是「YAML 里写了什么就发什么」。
- **④ A 的两条硬约束（逐条落点）**：
  1. **声明必须与策略产物绑定**：策略版本 = `H(strategy + strategy_params)`（真正提交给 core 的那两样）；锁指纹 = `H(策略版本 ⊕ fill_timing ⊕ slippage_rate ⊕ commission_rate)`，与策略版本同一条 hash 链。`pipeline.declareLock` 在**创建期**派生并绑定到 `(run, 策略版本)`：同一策略版本出现第二份锁 ⇒ `errors.Is(err, client.ErrLockedParamsDrift)`，出网前拒绝、零请求。只改锁值（版本不变）⇒ 指纹变 ⇒ 拒；改了策略内容（版本也变）⇒ 新策略，允许新口径。`LockDeclaration.Verify` 复算指纹，改值沿用旧指纹即 `ErrLockFingerprintMismatch`。
  2. **缺 `fill_timing` 不许补默认值**：`DeriveLock` 对缺键 / 空值 / 未知口径一律 `ErrLockDeclarationMissing` 并点名 `backtest.fill_timing`（费率缺键同理），**一个请求都不发**；`ParseConfig` 单独记录三个锁键是否真的出现（结构体零值分不清「没写」与「写了空」）；代码里拼的 `Config` 不算策略产物，直接拒。生成器写的是**声明**（进 YAML、进 `result.YAMLConfig`），不是消费侧默认值。
- **⑤ B / C 为什么不选（具体到哪一步会把「锁定」变成「碰巧一致」）**：
  - **B（run 级配置 / 探索请求提供锁，YAML 不承载口径）**：锁落在**策略产物之外**，指纹无处可挂 —— 只能对「本次进程的配置」取哈希。于是策略版本变了而锁不变（或反之）都没有任何可比的坐标：一旦部署配置恰好等于某个策略当初声明的口径，闸门就放行，看起来「锁定成立」，实际只是两份互不相识的值碰巧相等；有人改 YAML 的测量口径则完全不被观察（YAML 里根本没有该字段）。这正是「碰巧一致」。
  - **C（探索必须先有 Skill 才允许回测）**：探索主路根本不经过 `tools.Registry`（`loop → pipeline.Execute`），要让它有锁，只能在 pipeline 里再拼一份锁或用工具身份绕一圈。无论哪种，锁与「这次提交的策略产物」之间都没有 hash 关系：同一 Skill 声明的锁会被复用到参数已变的尝试上，锁定与产物的一致性只能靠人工相信 —— 又一次「碰巧一致」，且改造面最大。
  - **共同缺陷**：两者都无法回答「这枚锁属于哪个策略版本」；A 的指纹把这两件事写进同一条链，才使得「改了 YAML ⇒ 指纹变 ⇒ 创建期拒」成为可判定的事实。
- **⑥ 判据与证据**：`go test ./pkg/ai/yaml -run 'TestDeriveLock_|TestLockDeclaration_|TestGenerator_Writes' -v`、`go test ./pkg/ai/pipeline -run 'TestPipeline_(BacktestCarriesYAMLLock|MissingFillTimingBlocksBeforeRequest|LockDriftRejectedAtCreation|LockDriftAllowsNewStrategyVersion)' -v`、`go test ./cmd/ai -run 'TestHTTPBacktestRunner_(CarriesDeclaredLockedParams|NoLockWithoutDeclaration)' -v`；四条破坏验证（缺键补默认 / 指纹不覆盖锁值 / 去掉 drift 闸门 / 适配器丢 ctx 锁）见 `reports/v2/E-V40-1/mutation.log（候选 A 一节）`。真栈：镜像按 agent `c2f9ca7` 构建，explore run `7ec1764e` exp 15 `completed`（stopped=exhausted，admission passed），`params.locked_params` = `next_open`/`0.001`/`0.0003`、`lock_fingerprint` = `deea2461…`、`strategy_version` = `18d06bc1…`；对照 exp 14 仍是 `params_unlocked`，见 `reports/v2/E-V40-1/real-stack.log`。
- **⑦ 边界**：指纹不进 wire（core 的 `locked_params` 严格三键，多键会被 400 `locked_params_invalid`，见 core `cmd/analysis/backtest_locked_params_test.go` 未知键用例），只留在 agent 侧记录；锁绑定已**持久化**到 `ai.lock_bindings`（主键 `strategy_version`，只增不改；冲突与「读不到台账」都 fail-closed；为什么落本仓见 `docs/db-schema.md` §4.3），跨进程不再是缺口；探索请求新增 `lock_declaration`（写进策略产物后再派生，用于口径对照/漂移演练，不绕开指纹与台账）。真栈演练：run `597bc3c9` 的 exp 16 completed 并绑定 `18d06bc1→deea2461`；run `218d5019`/`783cec20` 的 exp 17/18 仅把 YAML 锁值改成 same_close 即在**创建期**被 drift 拒、台账指纹未变、core 的 `run.backtest_results` 计数 14→14（零执行），见 `reports/v2/E-V40-1/real-stack-lock-bindings.log`。core 文档漂移（`openapi.yaml` 的 `initial_capital` 仍写 `default: 1000000` 且不在 required）**已由 core 侧修正**，本仓未改该文件。
