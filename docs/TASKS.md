---
status: active
last-verified: 2026-12-07
verified-by: 2026-12-07 V3.0 M0-01 agent 腿接契约 v0.25.1 收口（`AGENT-V3-M0-PROTOCOL-CONSUME`：contracts `research` 已发版，本仓 pin `v0.17.0 → v0.25.1`、删除本地重复 wire 类型、读面走契约严格解码（hash 重算比对 + 未知字段拒绝）；`protocol_ref` 冻结重放 / 每次 experiment 写 `research_context` / legacy 轮次标 `legacy_unfrozen` 且不写坐标；hash 不符、覆盖冻结字段、无凭证、超预算均拒绝，replay 与坐标写回失败可见；判据与两条破坏验证见 `reports/v2/M0-01/mutation.log`；真实 orchestration 联调已于同日 C2 收口：8 场景逐条真栈实测（含带真 `JWT_SECRET` 的变体栈），判据与 M1~M4 破坏验证见 `reports/v2/M0-01/mutation.log` 的 C2 节；发现但未修的 orchestration/core purge>0 窗口切分分歧等限制见该条 ⑦）；此前：2026-12-04 `AGENT-DEFECT-WIRE-JSON-TAG` 消费侧收口（contracts 守卫 v0.15.0 已随 pin `v0.17.0` 到手；本仓在 `pkg/ai/client` 序列化点新增 `wire_contract_test.go`：请求体键集合精确、拒绝 Go 字段名形状的键、窗口四字段三态逐项断言；破坏验证改键即红 / 逐字节还原即绿，见 `reports/v2/AGENT-DEFECT-WIRE-JSON-TAG/mutation.log`）；此前：2026-12-01 E-V29-2 错误三要素 agent 腿收口（`pkg/ai/diag` 统一「谁的问题 / 错在哪 / 怎么修」：意图解析 / 工具入参 / 技能声明 / 回测拒绝 / 委员会拒绝五个出口全部改造，`New` 在构造期拒绝笼统文案（「参数错误」「执行失败」等）；判据 `go test ./pkg/... -run TestErrorOwnership -v`，两条破坏验证见 `reports/v2/E-V29-2/mutation.log` M1/M2；**设计 §3 该行落点在 core `pkg/strategy`，core 腿未建，E-V29-2 整体不声称通过**）；此前：2026-12-01 V-41 委员会生产接线收口（`debate.Committee` 按本轮真实产物开会：回测结果引用 / 验证裁决 / 因子证据；回测引用与验证裁决任一缺席即 `inconclusive`「无法评估」而不是通过；`Admission` 改必填三态 `state`（passed / rejected / not_convened），零值与「未开会」都不可当通过；未装配委员会 `Run` 报 `ErrCommitteeNotWired`、handler `Start` 503；判据 `TestCommittee_*`/`TestDebateGate`/`TestExploreHandler_CommitteeNotWired`，两条破坏验证见 `reports/v2/E-V41-2/mutation.log` M4/M5）；此前：2026-12-01 V-41 记忆持久化腿收口（新增 `ai.experience` 与 `ai.experience_decisions`：写入 → 重启 → 召回判据在真库跑通；provenance/claim_key/解释准入与矛盾检出复用 `pkg/ai/memory` 同一套口径，过期进 `Expired`、矛盾进 `Conflicts`、归因双向可查；两条破坏验证见 `reports/v2/E-V41-{3}/mutation.log` 持久化节）；此前：2026-12-01 contracts 升 v0.17.0 三态迁移收口（窗口四字段 int→*int：未提供发 `null`、显式 0 工具层先拒、正常值逐字段进 wire；`MarketRegime.Sentiment` 与 `MaxDrawdownDate` 转指针，nil「未计算/无回撤」不再折成 0/零时刻；`risk_free_rate` 本仓无发送路径，nil=省略即现状，不新增字段）；此前：2026-12-01 V-41 交易委员会 agent 腿收口（`I-V41.P1/P2` 角色与协议——无证据论点不计票、模型自述不算证据、分歧结构化；`I-V41.P4/P5` 经验库——无 provenance 不入库、过期与矛盾如实报出、决策归因双向可查；`I-V41.P3` loop 证据门槛——未过上门槛拒绝开跑并给理由，`Skipped` 与 `Passed` 分开记；`I-V41.P6` 走既有 fail-closed 分类不新增门禁；判据 `TestRoles`/`TestProtocol`/`TestDebateGate`/`TestExperienceStore`/`TestMemoryInLoop` + 八条破坏验证）；此前：2026-12-01 contracts 升 v0.14.0 收口（滑点默认 0.001 三方钉住；walk-forward wire 键随 v0.13.0 json tag 修为 snake_case，修掉「窗口参数静默失效」；登记缺陷 `AGENT-DEFECT-WIRE-JSON-TAG` 与需求单 `CONTRACTS-REQ-01`）；此前：2026-12-01 V-40.P2 校验口径下推 pipeline 收口（run 级 `DiscoveryConfig.LockedParams` 进校验闸门；不可校验/漂移/未执行回测一律不算通过；产物记录本次口径）；此前：2026-12-01 V-40.P2 校验腿收口（L3/L4 校验回测的锁值只取自被校验对象声明；未声明 ⇒ 不发请求、结论进报告；drift 分类不可重试；`AGENT-V2-W5-VALIDATE-LOCKED-PARAMS` 转完成）；此前：2026-12-01 V-40 Skill 契约三条施工收口（`I-V40.P1` 契约 + 宿主执行入口 / `I-V40.P5` 版本复现 / `I-V40.P6` 技能审计；`I-V40.P2` 落 core、`I-V40.P3` 落 orch、`I-V40.P4` 落 analytics，三条 ⏸）；此前：2026-12-01 V-39 MCP 面四条施工收口（`I-V39.P1` 只读 Server / `I-V39.P2` schema 入参校验 / `I-V39.P3` capability / `I-V39.P5` 审计与落库；`I-V39.P4` 因落点在 kit/core 挂起为 `AGENT-V2-W5-MCP-SANDBOX-NETWORK-DECLARATION` ⏸）；此前：2026-12-01 `AGENT-WALKFORWARD-UNDEFINED-METRICS` 施工收口（walk-forward 报告 `null` 显式判「未定义」、L4 gate 不再把 `null` 当 0 用，`undefined_metrics` 透传到摘要与窗口；见 `completed-2026-12-01`）；此前：2026-12-01 `AGENT-DATA-SERVICE-TOKEN` 施工收口（`DataSourceClient` 补服务凭证，空值不发头；真鉴权隔离栈 `tellurion-realauth` 第 1 态实测 3 轮 explore：4 completed / 2 invalid / 0 环境失败，`ai.ai_costs` 8 calls / $0.016303；见 `completed-2026-12-01`）；此前：2026-11-30 `AGENT-EXPLORE-LOOKBACK-BAR-BOUND` 施工收口（lookback 上界按窗口交易日历 bar 数派生，窗口过短 400 / 读面失败 503；隔离栈同口径 10 轮 10/10 ok、zero_trades=0，总耗时 4001.8s，`ai.ai_costs` +20 calls / +$0.034858；见 `completed-2026-11-30` 首条）；此前：2026-11-30 两单重开条件复核（`AGENT-COPILOT-WORKING-DIR` ⛔ 维持：环境半条满足、决策半条空缺且 v2 目标 0 处提 Copilot；`AGENT-S2-HYPOTHESIS-SOURCE` ⏸ 维持：`CORE-S1-EXIT-EVIDENCE` 仍 ⏸）；此前：2026-11-30 `AGENT-UNIVERSE-POOL-RESOLVE` 施工收口（universe 别名 → data 时点成分 → 显式 `stock_pool`，两笔提交 `832448d`/`b6051e5`；真栈 run `da22e609` exp 34-37 verdict 落库、冗余 compared=1/2/3；负向 universe=all 点名报错且 core 零请求；见 `completed-2026-11-30` 第二条）；此前：2026-11-30 v2.0 门禁 P1b `AGENT-V2-P1B-REDUNDANCY-EXISTING` 施工收口（读码确证生产循环从不传 `Existing` ⇒ 冗余维整轮恒未评估；补「本轮已有策略」注入 + 读数 note；三条测试先红后绿，破坏验证两次复红、逐字节还原复绿；真栈端到端腿因 Docker engine 未运行如实登记未覆盖；见 `completed-2026-11-30`）；此前：2026-11-30 v2.0 门禁立单（P1b `AGENT-V2-P1B-REDUNDANCY-EXISTING` ⬜：冗余维 `Existing` 输入待证伪 / 补齐；Python 与向量粗筛、P2b challenger 不立项并写明理由）；此前：2026-11-13 `AGENT-S2-HYPOTHESIS-SOURCE` 按主任裁决维持挂起（ODR-074 D9；补记「加列已解锁」实测：core 七表 DDL 退役、`TestSchema_ColumnsMatchCore` 退场，阶段门 = S1 出口为唯一阻因）；此前：2026-11-13 `AGENT-PROBE-HEALTHZ` / `AGENT-README-DEPENDENCY-WORDING` / `AGENT-CI-GATES` 施工收口（`/healthz` 规范名 + `/health` 兼容别名；README 依赖口径统一；CI 起 `postgres:16` + gofmt 门 + 覆盖率门 60〔实测 65.6%〕；见 `completed-2026-11-13`）；此前：2026-11-13 五角审查立单（只立单不施工）——档 2（产品设计）新立 `AGENT-S2-HYPOTHESIS-SOURCE` ⏸；档 3（实现）新立 `AGENT-PROBE-HEALTHZ` ⬜（随 core 伞 `X-PROBE-CANONICAL-HEALTHZ`）/ `AGENT-README-DEPENDENCY-WORDING` ⬜；档 4（测试）新立 `AGENT-CI-GATES` ⬜；`AGENT-COPILOT-WORKING-DIR` 维持 ⛔。此前：2026-11-12 `AGENT-ADOPTION-DECISION-JSON-TAGS` ✅ 完成（`AdoptionDecision` 补 snake_case json tag，`calibration.entries[]` 与 api-schema / 201 回显归位；新增精确键集合契约测试，破坏验证复红/复绿）；此前同日 `AGENT-REVIEW-PENDING-SOURCE` ✅ 完成（`GET /api/explore/review/pending` 上游读面，形状按 core 已定稿契约；施工记录与口径边界见归档）；此前同日 UI 子台账 B-06 批次——`AGENT-EXPLORE-INTERVENTIONS` ✅ 完成（三条干预写面 G2 指方向 / G3 追问 / G4 标记 + adoption/calibration 契约回显，4 个原子 commit `76c98ee`/`9b4e381`/`4d27919`/`2f4b8a1` 已推 `origin/main`）；再此前： 2026-11-12 台账卫生批次——8 条已完成项（`AGENT-FACTOR-TOOLS-UNAVAILABLE` / `AGENT-HERMES-DOCS-ADR041` / `AGENT-EXPERIMENT-COUNT-SURFACE` / `AGENT-INTERVENTION-ADOPTION-LEDGER` / `AGENT-HYPOTHESIS-FILTER` / `AGENT-LLM-BUDGET-GATE` / `AGENT-EXPLORE-STATE-REAP` / `AGENT-CAUSAL-PARSE-TESTS`）原文逐字移入归档并补索引行，活跃层仅剩 `AGENT-COPILOT-WORKING-DIR` ⛔。此前： 2026-11-12 挂起任务处置批次（主任指令）——`AGENT-RUNBOOK-GAP` ✅ 完成（新增 `docs/runbook.md`：起停、`/health` vs `/readyz`、DB 不可达、`ai.*` 迁移缺失、`AI not configured`、`chain sink not configured`、`sandbox_rejected` 分支；命令/端口/env 逐项对照代码、Dockerfile、compose；`SERVICE.md` 的 `truth.runbook` 已指向该文件）；`AGENT-COPILOT-WORKING-DIR` 复核维持 ⛔：Docker 29.9.3 实测可用，重开条件的环境半条已满足，剩主任投入决策（B/C/继续挂）；kit v0.5.0 行号施工时重核。此前： 2026-11-12 `X-LOW-CLEANUP` agent 腿——核 `/api/health` 豁免注册：本进程只注册 `/health` / `/readyz` / `/api/readyz` / `/metrics` / `/api/auth/*`，无 `/api/health`；`aiPublicPaths` 与 `rateLimitExemptPaths` 两表均删除该条并改写注释（不再宣称「与 core 逐字一致」）；同日 `X-DEP` 补 Dockerfile 工具链 `golang:1.26.11-alpine`（实建通过）；2026-11-12 `X-CI-RACE-STATICCHECK` 补 CI 的 `-race` 与 `staticcheck` 门（存量 23 条告警按裁决 A 修干净、无配置基线；SA4010/SA4006 各单独 commit；`-race` 用 Docker golang:1.26 全量跑通 EXIT=0）；2026-11-12 `X-AGENTS-DEPENDENCY-TABLE` `AGENTS.md` §4 依赖表按实际 `go.mod` 订正（contracts v0.10.0 / kit v0.5.0 / pgx v5.11.0）；2026-11-12 `X-DEP-BUMP-CONSUMERS` 本仓腿：kit `v0.2.0 → v0.5.0`、`go` 1.25.0 → 1.26.11、pgx 随 MVS 到 v5.11.0；CI 增 `govulncheck` 门；降版破坏验证复红/还原复绿；`build/vet/test` 全绿；2026-11-11 全面审查 W7 台账立单（A5 授权）——新立 7 条六字段单（`AGENT-HERMES-DOCS-ADR041` / `AGENT-EXPERIMENT-COUNT-SURFACE` / `AGENT-INTERVENTION-ADOPTION-LEDGER` / `AGENT-HYPOTHESIS-FILTER` / `AGENT-LLM-BUDGET-GATE` / `AGENT-EXPLORE-STATE-REAP` / `AGENT-CAUSAL-PARSE-TESTS`），证据坐标引 ODR-068/071（`tellurion-docs:docs/archive/odr/`）；`AGENT-COPILOT-WORKING-DIR` 经 W4 复核维持 ⛔（去重，不另立单）；本轮只立单不修复。此前 2026-11-11 `AGENT-COPILOT-WORKING-DIR` 取证与裁决：同进程「每作业临时目录」不满足四条底线（无命令白名单、`BuildExecutor` 无 env 导致 GOCACHE/HOME 落在沙箱根外、runner 无网络/FS 隔离），且运行镜像 `alpine:3.19` 无 Go 工具链；选定容器化构建沙箱，按指令只出方案与单（状态 ⛔，含 A/C 退出条件与重开条件）。此前 2026-11-10 补真库腿——`TestSaveFactorCandidates_Integration` 在独立 PG 实例（`127.0.0.1:5433`，库 `tellurion`）上真跑通过（此前记「无库 SKIP」已失效），`pkg/aistore` 全包绿。此前 QT-32-B 收口（2026-11-10）—— 生成物接资产服务：`pkg/ai/client` 新客户端（建定义 → 传源码 → 产物载体 build+轮询）、copilot 登记端口 fail-closed、`ai.generation_chain` 并列四列坐标（幂等 ALTER 兼容存量库）；4 条破坏验证改坏即红、还原复绿；真库 round-trip 通过；gofmt/build/vet 0，全仓仅两条 QT-17 ③ 前置既有红（本文件 :187）。此前 SVC-CORE-AI-RETIRE 收口（core 七表 DDL/实现/seed 清零；本仓反向护栏翻面 + 停写腿兼容旧表不存在）。此前 2026-10-25 QT-32-A（G8 agent 腿）—— ai.generation_chain 留痕 + copilot 的 promote 闸门；8 条破坏验证改坏即红、还原 SHA 一致；门禁 build/vet/test 全 EXIT=0。此前 QT-17 ④ 停写复核（同日）
completed-2026-12-01: `AGENT-V2-V40-EXPLORE-LOCKED-PARAMS` ✅（候选 A 裁决落地：YAML 即策略产物声明面。`pkg/ai/yaml` 的 `backtest` 段补 `fill_timing`（生成器把它显式写进 YAML，与 AD-3 本金同形的**可见声明**），`ParseConfig` 单独记录三个锁键是否真的出现 —— 缺键与空值不再同义。新增 `yaml/lock.go`：策略版本 = H(strategy + strategy_params)，锁指纹 = H(策略版本 ⊕ 三值)，`DeriveLock` 缺任一键即 `ErrLockDeclarationMissing` 并点名 `backtest.fill_timing`、不补默认值，未知口径 / NaN / 代码里拼的 `Config` 一律拒；`Verify` 复算指纹，改值却沿用旧指纹即 `ErrLockFingerprintMismatch`。pipeline 在**创建期**派生锁并绑定到 (run, 策略版本)：同一策略版本出现第二份锁 ⇒ `client.ErrLockedParamsDrift`，出网前拒绝且零请求；出网经 `client.WithLockedParams` 下传，`Result.Lock` 与实验 `params` 记录指纹与策略版本。`cmd/ai` 适配器只在显式锁为空时搬运 ctx 声明，没有声明就一个 `locked_params` 都不带。两条硬约束（锁必须与策略产物/版本同一条 hash 链；缺 `fill_timing` 不许补默认）与 B/C 的不选理由见归档。判据 `go test ./pkg/ai/yaml -run 'TestDeriveLock_|TestLockDeclaration_|TestGenerator_Writes' -v` / `go test ./pkg/ai/pipeline -run 'TestPipeline_(BacktestCarriesYAMLLock|MissingFillTimingBlocksBeforeRequest|LockDriftRejectedAtCreation|LockDriftAllowsNewStrategyVersion)' -v` / `go test ./cmd/ai -run 'TestHTTPBacktestRunner_(CarriesDeclaredLockedParams|NoLockWithoutDeclaration)' -v`；四条破坏验证（缺键补默认 / 指纹不覆盖锁值 / 去掉 drift 闸门 / 适配器丢 ctx 锁）见 `reports/v2/E-V40-1/mutation.log（候选 A 一节）`。真栈 `tellurion-realauth` 一轮 explore（镜像按 agent `c2f9ca7` 构建）：run `7ec1764e` exp 15 `completed`，`params.locked_params` = next_open/0.001/0.0003 且 `lock_fingerprint` / `strategy_version` 落库；对照 exp 14 为 `params_unlocked`，见 `reports/v2/E-V40-1/real-stack.log`。提交 `c2f9ca7`（声明面）+ `847171a`（持久化绑定）+ `44b4abc`（首轮真栈证据），演练证据 `reports/v2/E-V40-1/real-stack-lock-bindings.log`。边界：指纹不进 wire（core 的锁定块严格三键，多键会被 400 `locked_params_invalid`）。锁绑定已**持久化**到 `ai.lock_bindings`（主键 `strategy_version`，只增不改；冲突与「读不到台账」都 fail-closed，理由见 `docs/db-schema.md` §4.3）；探索请求新增 `lock_declaration`（写进策略产物后再派生，用于口径对照/漂移演练，不绕开指纹与台账）。真栈演练：exp 16 completed 并绑定 `18d06bc1→deea2461`，exp 17/18 只改 YAML 锁值即在**创建期**被 drift 拒、台账指纹未变、core 的 `run.backtest_results` 计数 14→14（零执行），见 `reports/v2/E-V40-1/real-stack-lock-bindings.log`。另记：core 文档漂移（`openapi.yaml` 的 `initial_capital` 仍写 `default: 1000000` 且不在 required）**已由 core 侧修正**，本仓不碰该文件。）
completed-2026-12-01: E-V29-2 错误三要素 agent 腿 ✅（`I-V29.P3/P6` 的 agent 侧出口统一：新增 `pkg/ai/diag`，一条错误必须结构化成「owner（用户输入 / 策略定义 / 平台配置 / 上游服务）+ subject（点名字段 / 文件 / 产物）+ problem（具体缺什么或错在哪）+ remedy（下一步动作）」；`New`/`WithCause` 构造期即拒绝缺要素与笼统文案（`参数错误`/`执行失败`/`error` 等精确匹配集合），字段不导出，杜绝「先建出来再忘记校验」；`Validate(err)` 作为判据，裸 `fmt.Errorf` 与直接透传的上游错误同样不合格。五个出口改造：意图解析（空描述 / 编码不可用 ⇒ 用户输入 + 点名 description + 重发办法）、工具入参（`SchemaViolation` 三要素化，工具声明坏掉时 owner 改判平台配置）、技能声明（`SkillSpec.Validate`/`EnforceToolLock`/产物 schema ⇒ 策略定义或上游服务 + 点名字段 + 改法）、回测拒绝（三个锁定码 owner 按责任方分开：`params_unlocked`/`locked_params_drift` ⇒ 平台配置、`locked_params_invalid` ⇒ 策略定义、5xx ⇒ 上游服务）、委员会拒绝（门槛拒绝 ⇒ 策略定义 + 逐条理由 + 补证路径；未装配 ⇒ 平台配置 + 装配动作）。分类哨兵全部保留（三要素经 `Unwrap` 与 `errors.Is` 并存）。判据 `go test ./pkg/... -run TestErrorOwnership -v` 五个出口各一条真跑，另有「三要素缺一 / 笼统文案 ⇒ `Validate` 必拒」的内部负向用例；两条破坏验证（工具入参与回测拒绝的 problem 改回「参数错误」⇒ EXIT=1，逐字节还原复绿）见 `reports/v2/E-V29-2/mutation.log`；全量 `go test ./... -count=1` 绿；边界：设计 §3 的 `E-V29-2` 行落点在 core `pkg/strategy`（`TestFailFast`/`TestReadableError` 仍未建），本条只交付 agent 侧腿，该编号整体不声称通过；`cmd/ai` 里个别 handler 级字符串错误未纳入本轮）
completed-2026-12-01: V-41 委员会生产接线 ✅（`I-V41.P3` 从「调用方给结论」接成生产可用：`pkg/ai/debate/committee.go` 的 `Committee` 只按案卷（`Docket`）里的真实产物投票——回测引用 `backtest:<id>` / `experiment:<id>`、验证裁决 `verdict:experiment:<id>`、因子证据 `experiment:<id>#factors`；回测引用与验证裁决任一缺席即强制 `inconclusive` 并在理由里逐项点名缺什么，`SourceModelClaim` 不算证据。`pkg/ai/loop` 把 `Admission` 从 `passed`/`skipped` 两个 bool 改成必填三态 `state`（`passed` / `rejected` / `not_convened`），`Passed()` 只认显式 `passed`、`Skipped()` 只认 `not_convened`，零值不属于任何一态；`ErrCommitteeNotWired` 让未装配直接报错、一次都不跑；委员会在循环跑完后开会（开跑前没有产物可审），拒绝的是交付不是事实。`cmd/ai` 探索 handler 默认装配委员会，未装配 `Start` 返回 503，状态响应带 `admission`（含拒绝理由），被拒时不再做因果叙述。判据 `go test ./pkg/ai/debate -run TestCommittee -v` / `go test ./pkg/ai/loop -run TestDebateGate -v` / `go test ./cmd/ai -run TestExploreHandler -v`（全量 `go test ./...` 不带 DSN 绿）；两条破坏验证（把「无委员会 ⇒ 通过」写回去 / 摘掉「必需证据缺失 ⇒ 无法评估」）见 `reports/v2/E-V41-2/mutation.log` M4/M5；提交 `212ef12`；边界：真 walk-forward OOS 报告仍不在探索链路产出（`Docket.OOS` 已留字段、当前无人传））
completed-2026-12-01: V-41 记忆持久化腿 ✅（`I-V41.P4/P5` 从进程内首切片补齐为真库持久化：新增 `ai.experience` 与 `ai.experience_decisions`（DDL 在 `pkg/aistore/schema.go`，口径登记在 `docs/db-schema.md`）；`pkg/aistore.ExperienceStore` 的 `Put`/`Recall`/`Conflicts`/`RecordDecision`/`DecisionsFor`/`EntriesFor` 与内存实现共用 `pkg/ai/memory` 的 `ValidateEntry`/`EntryID`/`DetectConflicts`/`ValidateDecision`/`SameIDs`，不另写一套规则；过期条目**不删**、召回进 `Expired`，同 `ClaimKey` 成功与失败并存进 `Conflicts` 且双方条目都返回；决策归因同事务校验「引用存在 + 归属不可改写」。判据 `TEST_DATABASE_DSN=<隔离栈> go test ./pkg/aistore -run TestExperienceStore_SurvivesRestart -v`（写入 → 关池 → 新池召回，三件事都成立）；两条破坏验证（过期拆分摘掉 / 矛盾检出摘掉）见 `reports/v2/E-V41-3/mutation.log` 持久化节；`schema_test` 的索引解析放宽了可选的 `USING <method>`（只放行语法，仍从表名判断是否只碰 `ai.*`））
completed-2026-12-01: contracts 升 `v0.17.0`（AD-1…AD-11 三态迁移）✅（`domain.WalkForwardParams` 四个窗口字段 `int → *int`：`walk_forward_validate` 工具改为「没填 ⇒ nil，交给 core 默认」，不再代填 250/60 掩盖「用户没填」；显式 0/负数仍在工具层 `ErrInvalidArgs` 拒绝；`step_days` 只在给了 `test_days` 时跟随其值以保持不重叠窗口口径。`domain.MarketRegime.Sentiment` 与 `domain.BacktestResult.MaxDrawdownDate` 改为指针：客户端三态透传（键缺失 ⇒ nil，显式 0 ⇒ 0），摘要里 nil 日期渲染为空串而不是 `0001-01-01`。`risk_free_rate` 本仓无发送字段（core 侧引擎默认），故「nil = 省略」即现状，未新增字段。判据 `TestWalkForwardValidateTool_Execute` / `TestWalkForwardValidateTool_Execute_PartialWindow` / `TestWalkForwardValidateTool_Execute_ZeroTrainDays` / `TestRunWalkForward_WindowParamsTriState` / `TestGetMarketRegimeTool_SentimentTriState` / `TestRiskClient_DetectRegime_SentimentTriState` / `TestRunBacktest_MissingMaxDrawdownDateStaysNil` + 四条破坏验证见 `reports/v2/v017-contracts-migration.log`；`internal/conformance` 对 v0.17.0 语料实跑通过）
completed-2026-12-01: V-41 交易委员会 agent 腿 ✅（`pkg/ai/debate`：角色动作表把 `override_risk`/`place_order`/`change_risk_limit` 在任何角色下一律拒为越界；辩论协议要求每条论点带可追溯证据引用（`SourceModelClaim` 单列拒绝），无证据论点不进结论不计票，分歧落成带双方 `Position` 与证据的 `Disagreement`。`pkg/ai/memory`：无 provenance/无 `claim_key`/无解释不入库；过期条目进 `RecallResult.Expired`、矛盾按 `ClaimKey` 分组进 `Conflicts` 且两条都返回（不静默取最新）；`RecordDecision`/`DecisionsFor`/`EntriesFor` 让「哪条记忆影响了哪个决策」双向可查。`pkg/ai/loop`：`MemoryProposer` 召回经验写进假设与 `Attempt.MemoryRefs`，读不到降级为无记忆并留痕，归因写不进去则不开跑；`DebateGate` 对没证据/角色越界/未解分歧/结论为反对一律拒绝开跑并逐条给理由，无辩论结论时 `Admission.Skipped=true` 与 `Passed` 分开记。判据 `TestRoles`/`TestProtocol`/`TestDebateGate`/`TestExperienceStore`/`TestMemoryInLoop` + 九条破坏验证见 `reports/v2/E-V41-1/mutation.log`、`reports/v2/E-V41-2/mutation.log`、`reports/v2/E-V41-3/mutation.log`；提交 `9e5c174`（入口）+ `2990692`（门槛复检结论内论点）；边界：`I-V41.P6` 走既有 fail-closed 分类未新增门禁、经验库进程内、委员会结论未接生产）
completed-2026-12-01: V-40.P2 校验口径下推到 pipeline ✅（`pipeline` 改调 `ValidateGeneWithDeclaration`，声明来自 run 级 `DiscoveryConfig.LockedParams`（不补默认值），本次实际口径记进 `DiscoveryResult.LockedParams`；level ≥ L3 必须 `LockStatus==locked` 才算通过——`unverifiable`/`drift`/未执行回测一律 rejected 并点名缺键与配置位置，堵掉「以符合口径的名义关掉验证阶段」；判据 `go test ./pkg/ai/pipeline -run 'TestDiscovery(ValidateFactors|Run_RecordsLockedParams)' -v` + 三条破坏验证见 `reports/v2/E-V40-{1}/mutation.log`；提交 `e334b1d`）
completed-2026-12-01: `AGENT-V2-W5-VALIDATE-LOCKED-PARAMS` ✅（校验回测带锁：L3/L4 的 `locked_params` 只取自被校验对象的声明（`ValidateWithDeclaration` 的 declaration，来源是策略产物 / `SkillSpec.LockedParams`），工具层与校验器都不代填；未声明/声明不全 ⇒ **不发请求**，结论按 `LockStatusUnverifiable` 进 `Errors` 并点名缺失键；drift ⇒ `LockStatusDrift` + 不可重试，不降级成 warning；L4 每窗口走 `LockedBacktestRunner`，只实现 `BacktestRunner` 的执行体 fail-closed；判据 `go test ./pkg/ai/agents -run 'TestValidate.*LockedParams' -v` + 四条破坏验证见 `reports/v2/E-V40-{1}/mutation.log`；提交 `a2b2e4b`）
completed-2026-12-01: V-40.P2 回测参数锁 agent 腿 ✅（`BacktestTool` 声明 `fill_timing`/`slippage_rate`/`commission_rate` 必须由技能锁定并组装成 `locked_params` 随请求下发；`skill.Host` 对未声明锁的技能在执行前以 `ErrSkillUnlocked` 拒绝（请求不发出、审计记 `spec_invalid`）；`client` 把 core 的 `params_unlocked`/`locked_params_invalid`/`locked_params_drift` 分流成三个哨兵错误，drift `Retryable()==false` 不得静默重试；core 侧闸门由 core 仓同日落地，`AGENT-V2-W5-SKILL-LOCKED-PARAMS` 由挂起转完成）
completed-2026-12-01: V-40 Skill 契约三条 ✅（`I-V40.P1` 契约 + 宿主执行入口——`pkg/ai/skill` 的 `SkillSpec`/`SkillRun`/`Host`，计算仍经 `tools.Registry`，产物按声明校验，覆盖锁定参数即拒；`I-V40.P5` 版本复现——`BuildRepro` 指纹覆盖 skill/版本/工具/模型/参数，缺坐标即 `ErrNotReproducible`；`I-V40.P6` 审计——`ai.skill_runs` 落输入/产物摘要、工具、数据/模型版本，审计写不进去则结果不交付；判据 `TestSkillSpec`/`TestSkillRunHost`/`TestSkillRepro`/`TestSkillAudit` + 真库腿；`I-V40.P2/P3/P4` 落点在 core/orch/analytics，按三条 ⏸ 挂起）。原文与施工记录在 `docs/archive/tasks-archive-2026-12.md`
completed-2026-12-01: V-39 MCP 面四条 ✅（`I-V39.P1` 只读 Server —— 写工具拒绝而不降级成只读；`I-V39.P2` schema 入参校验 —— 点名字段/期望/收到；`I-V39.P3` capability —— 工具/路径/数据域/限额；`I-V39.P5` 审计闸门 + `ai.mcp_tool_calls` 落库 —— 成败都记、超限留证；四笔原子提交 `c643e46`/`ca88929`/`fabed94`/`f201362`，判据 `TestSchemaValidation`(10) / `TestCapability`(9) / `TestMCPAudit`(8) / `TestReadOnlyServer`(12) + 真库腿，破坏验证四条复红/还原复绿见 `reports/v2/E-V39-*`）。`I-V39.P4`（`E-V39-3`）落点在 kit/core，按 `AGENT-V2-W5-MCP-SANDBOX-NETWORK-DECLARATION` ⏸ 挂起；原文与施工记录在 `docs/archive/tasks-archive-2026-12.md`
completed-2026-12-01: `AGENT-WALKFORWARD-UNDEFINED-METRICS` ✅（`walkForwardSummary` / `windowSummary` 透传 `undefined_metrics`；L4 gate 在 `avg_degradation` / `avg_test_sharpe` 未定义时 `Passed=false` 且 `reason="not enough defined metrics to judge: …"`，不再把 JSON `null` 解成 `0` 当数值；进程内 NaN 直连旧口径不变；新增线上形状用例 + 门禁三绿），原文与施工记录在 `docs/archive/tasks-archive-2026-12.md`
completed-2026-12-01: `AGENT-DATA-SERVICE-TOKEN` ✅（`builtin.WithServiceToken` + `data_service.token`/`DATA_SERVICE_TOKEN`；空值不发头＝开放态行为不变，真鉴权态 401 显式失败不静默降权；改动的三条读面〔成分股 / 交易日历 / OHLCV〕共用 `doGet` 一处注入；客户端两条用例 + 破坏验证复红后还原；真栈 `tellurion-realauth` 第 1 态实测 explore 3 轮 4 completed / 2 invalid / 0 环境失败），原文与施工记录在 `docs/archive/tasks-archive-2026-12.md`
completed-2026-11-30: `AGENT-EXPLORE-LOOKBACK-BAR-BOUND` ✅（上界 = 窗口交易日数 - `yaml.LookbackBarMargin`；窗口过短 400、日历读面失败/未装配 503，不退回 250；新增文件 100% 覆盖，两条破坏验证复红后还原；隔离栈 `tellurion-next` 同口径 10/10 ok、`zero_trades` 0、单轮 363~429s、总 4001.8s、`ai.ai_costs` +20 calls / +$0.034858；同请求两轮 sharpe 全等），原文与施工记录在 `docs/archive/tasks-archive-2026-11.md`
completed-2026-11-30: `AGENT-V2-P1B-REDUNDANCY-EXISTING` ✅（提交见 `git log --grep AGENT-V2-P1B-REDUNDANCY-EXISTING`；`pkg/ai/loop.Run` 把「本轮已有策略」喂进冗余维、`redundancyChallenges` 补读数 note；`validation` 90.1% / `loop` 97.8%；真栈端到端腿因 Docker engine 未运行如实登记未覆盖），原文与施工记录在 `docs/archive/tasks-archive-2026-11.md`
completed-2026-11-30: `AGENT-UNIVERSE-POOL-RESOLVE` ✅（提交 `832448d` 别名→显式票池解析、`b6051e5` lookback 参数修复；`stock_pool.go` 91.7%；真栈 run `da22e609` exp 34-37 verdict 落库、冗余 compared=1/2/3；负向 universe=all 明确报错；300 只 × 11 日受 core 60s 写超时限制已归 core 立单），原文与施工记录在 `docs/archive/tasks-archive-2026-11.md`
completed-2026-11-30: `AGENT-CORE-BACKTEST-SERVICE-TOKEN` ✅（`client.WithServiceToken` + `core_service.token`/`CORE_SERVICE_TOKEN` + compose 透传；容器内 explore 真跑通过；客户端三条单测 + 破坏验证），原文与施工记录在 `docs/archive/tasks-archive-2026-11.md`
completed-2026-11-13: `AGENT-PROBE-HEALTHZ` / `AGENT-README-DEPENDENCY-WORDING` / `AGENT-CI-GATES` ✅（提交见 `git log --grep AGENT-CI-GATES` 等；`/healthz` + `/health` 别名、README 口径、CI 库侧 21 条 SKIP→PASS + gofmt 门 + 覆盖率门 60〔实测 65.6%〕），原文与施工记录在 `docs/archive/tasks-archive-2026-11.md`
---

# TASKS — tellurion-agent 未完成项

> **归档说明（2026-11-11）**：本文件已瘦身为「只装未做的事」。2026-11-10 及以前已收口（✅）的任务原文、施工记录、验收输出与破坏验证，已逐字移入 [`docs/archive/tasks-archive-2026-11.md`](archive/tasks-archive-2026-11.md)；该文件顶部有「检索索引」表（ID / 标题 / 收口日期 / commit / 证据链接）。检索：`grep -n "<任务ID或commit>" docs/archive/tasks-archive-2026-11.md`。
>
> 状态：`⬜ 待做` / `🔶 进行中` / `⛔ 阻塞（有未解除前置）` / `⏸ 挂起（外部依赖或已裁决暂不实施；**不计入开放项**，重开须另立单并满足该条「重开条件」）` / `✅ 完成（附日期，随即移入归档）`

## 一、未做 / 挂起 / 外部依赖

### AGENT-V2-W5-MCP-SANDBOX-NETWORK-DECLARATION · 沙箱 `network=unsupported` 能力声明与运行时一致 [P2] ⏸ 挂起（落点在 kit / core，不在本仓）

> v2.0 门禁 V-39 · 设计点 `I-V39.P4`（`tellurion-docs:docs/design/v2-0-implementation-design.md` §V-39）· 证据项 `E-V39-3` · 归属：`tellurion-kit`（主）+ `tellurion`（core `pkg/sandbox` 的读写/进程限制）

- **① 目标**：让沙箱 runner 的**能力声明**与运行时一致——实测没有网络出网隔离，就必须声明 `network=unsupported` 并按不可信出网处理；不声明等于对外承诺了不存在的能力。
- **② 实测现状（2026-12-01，kit v0.5.0）**：`sandbox/runner/runner.go:61` 自述「❌ Network egress isolation (would need network namespaces / cgroups)」，`:62` 自述无文件系统 chroot；即今天既没有隔离、也没有「未支持」声明。设计指定的两处落点 `kit:sandbox/runner/runner.go` 与 `core:pkg/sandbox` 都在别的仓。
- **③ 为什么不在 agent 做**：agent 只是 runner 的消费方（`cmd/ai/builders.go` 引 `tellurion-kit/sandbox/*`）；在本仓代写能力声明等于替 kit 承诺能力，且改不到 kit 的公开契约面。本仓既有的 `AGENT-COPILOT-WORKING-DIR` ⛔ 管的是 agent 侧装配（工作目录/工具链/白名单），不承接本条。
- **④ 交接给谁**：kit 维护者在 runner 上加 `network=unsupported` 声明与 `TestCapabilityDeclared`；core 侧 `pkg/sandbox` 补读写/进程限制并沿用同一份声明口径。两者落完后，本仓在装配处标注「出网不可信」并补一条 agent 侧断言（另立单）。
- **⑤ 验收（E-V39-3）**：`go test ./sandbox/runner -run TestCapabilityDeclared -v` 在 kit 仓命中真实用例（不是零匹配绿）；声明值可被调用方读到且与实测能力一致。
- **⑥ 重开条件**：kit 发布带 `network=unsupported` 声明（或真的实现网络隔离）的版本 → 本仓升 kit、补装配侧断言，另立单执行。在此之前本仓**不得**声称 `E-V39-3` 通过。
- **agent 侧补充（2026-12-01）**：MCP 工具自身的**出网声明**（声明形状 / 校验点 / 留痕表三处设计未写死）已按 [`ADR-0004`](adr/0004-mcp-tool-egress-declaration.md) 在 agent 落地，证据见 `reports/v2/E-V39-2/network-declaration.md`。那与本条（kit/core 沙箱 runner 的能力声明）是两条腿：本条维持 ⏸，`E-V39-3` 仍不声称通过。

### AGENT-V2-W5-SKILL-HOST-ORCH · 技能执行宿主（队列 / 重试 / 告警）[P2] ⏸ 挂起（落点在 tellurion-orchestration）

> 设计点 `I-V40.P3` · 证据项 `E-V40-3`（宿主腿）· 归属：`tellurion-orchestration`（`internal/queue/worker.go`）

- **① 目标**：把技能调用放进队列宿主执行，失败重试并告警。
- **② 实测现状（2026-12-01）**：agent 侧已有同步宿主执行入口 `pkg/ai/skill.Host.Invoke`（过 `tools.Registry` 闸门、落 `ai.skill_runs` 审计），但**没有队列、重试与告警**；本仓没有队列设施，也不该自造一套调度中心。
- **③ 为什么不在 agent 做**：orch 已有 `internal/queue/worker.go` 与证据账本；在 agent 里再加一层队列就是两个调度中心，重试语义会打架。
- **④ 交接给谁**：orch 在 worker 里调用 agent 的技能执行面（协议待定，可能走 HTTP 或内部 API），重试/告警落在 orch。
- **⑤ 验收（E-V40-3 宿主腿）**：`go test ./internal/queue -run TestSkillExecution -v` 命中真实用例。
- **⑥ 重开条件**：orch 提供技能作业的入队接口、且 agent 暴露调用面（需先定协议，另立 ADR/单）。**E-V40-3 的复现性腿已在 agent 收口**（见归档），宿主腿未覆盖，登记时按两腿拆分，不合并声称。

### AGENT-V2-W5-SKILL-REPORT-SCHEMA · 诊断产物 `SkillReport` schema [P2] ⏸ 挂起（落点在 tellurion-analytics）

> 设计点 `I-V40.P4` · 证据项 `E-V40-2`（analytics 腿）· 归属：`tellurion-analytics`（`internal/analysis/report.go`）

- **① 目标**：结构化诊断产物（切片、敏感性、换手、回撤归因）字段稳定，不合 schema 拒绝发布。
- **② 实测现状（2026-12-01）**：agent 侧只校验**技能自己声明的产物字段**（`SkillSpec.Output`：缺字段 / null / 类型不符 / 非对象即失败）；诊断产物的跨仓 schema 在 analytics `internal/analysis/report.go`，本仓不持有那份定义，也**不复制**。
- **③ 为什么不在 agent 做**：产物 schema 的 owner 是产出诊断的 analytics；agent 侧再写一份就是第二个真相源，改一处必然漂移。
- **④ 交接给谁**：analytics 定义并版本化 `SkillReport`；之后本仓把技能的 `Output` 声明对齐那份 schema（只引用字段名与类型，不复制取值域）。
- **⑤ 验收（E-V40-2 analytics 腿）**：`go test ./internal/analysis -run TestSkillReportSchema -v`。
- **⑥ 重开条件**：analytics 发布 `SkillReport` schema → 本仓对齐技能声明并补联调。**E-V40-2 的契约腿已在 agent 收口**，analytics 腿未覆盖。

### AGENT-V3-M0-PROTOCOL-CONSUME · 探索请求接协议化研究（`protocol_ref` / `research_context` / legacy） [P1] ✅ 2026-12-07（contracts `research` v0.25.1 已发版，本仓改引真类型）

> 设计真相源：`tellurion-docs:docs/design/v3-0-m0-implementation-design.md`（`f435309`）；本仓不复制四对象定义，只做消费侧坐标与校验。

- **① 目标**：`POST /api/explore/runs` 增加可选 `protocol_ref`。给出时按冻结协议重放（日期 / 票池 / 搜索窗口 / trial 预算全部取自协议），每次 experiment 的 `params.research_context` 带协议坐标；不给出时保持既有行为但轮次标 `legacy_unfrozen`。协议 hash 不符、请求覆盖冻结字段、无凭证一律拒绝；replay 登记与坐标写回失败不吞错。
- **② 落点**：`pkg/ai/research`（**适配层，不含任何 wire 类型**：把契约对象投影成 `Plan`、`CheckOverrides`、`ValidateProtocolRef`、`legacy_unfrozen` 读面词）；`pkg/ai/client/research_client.go`（协议/宇宙读面走契约**严格解码** `ParseResearchProtocol`/`ParseUniverseSpec`，replay 受理；沿用鉴权链、**无 loopback 匿名例外**）；`pkg/ai/loop`（`Config.ResearchTrial` 每次尝试先登记坐标，失败则该次尝试失败）；`pkg/ai/pipeline`（`ExperimentContext.ResearchContext` 写入 `params.research_context`，写回失败判失败 + `params.degraded.research_context=failed`）；`cmd/ai`（`StartExploreRequest.ProtocolRef`、启动前读回与对账、legacy 轮次标 `legacy_unfrozen`、`research_service.url/token` 装配）。
- **③ 判据**：`go test ./pkg/ai/research ./pkg/ai/client -run 'TestBuildPlan|TestCheckOverrides|TestPlanContext|TestValidateProtocolRef|TestLegacyUnfrozen|TestResearchClient' -count=1 -v`；`go test ./cmd/ai -run 'TestExploreProtocol|TestExploreLegacy|TestTrialWriteback|TestExploreRejects' -count=1 -v`；`go test ./pkg/ai/pipeline -run TestExecute_Research -count=1 -v`。覆盖：hash 不一致拒（409 点名 content_hash；含「改 canonical 但不换 hash」与未知字段）、覆盖冻结字段拒（400 点名字段，零 replay）、超预算拒（409 trial_budget_exhausted）、无凭证 401 且零请求、未装配 503、legacy 轮次 `registration_mode=legacy_unfrozen` 且 **不写 `research_context`**（契约只有 retrospective 一态）、`research_context` 精确键集合、写回/插入失败可见。
- **④ 裁决与边界**：形状全部来自契约（v0.25.1 发布）：`wfa_plan` 四正整数必填、`purge_embargo` 合计 ≥1、`trial_budget.counting_rule=attempts`、`base_run_spec` 成本/种子/`fill_timing` 必填、`parameter_space` 仅标量、引用三向对账，均为契约 `Validate()` 的判定，本仓**不重算 canonical/hash**。**不做**：不改 contracts 仓、不复制镜像 DTO（本仓无 replace / 伪版本 / 第二份 wire 类型）、不新增 `hypothesis_source`、不改 `pkg/aistore`、不新建第二证据账。
- **⑤ 证据**：`reports/v2/M0-01/mutation.log`（本单两条破坏验证：跳过 ref 比对 ⇒ 红；legacy 伪装冻结坐标 ⇒ 红；C2 四条 M1~M4：读面漂移检查、预算耗尽哨兵、403 映射、未装配哨兵；每条均记录改动前 / 改坏态 / 还原后 SHA256，改动前与还原后逐字节一致）。全量 `go build ./...` / `go vet ./...` / `go test ./... -count=1 -p 1` 全 0。
- **⑥ C2 联调已收口（2026-12-07，真实 orchestration 服务，非 stub）**：8 场景逐条真栈实测并留请求/响应证据——① hash 一致受理且 `params.research_context` 落库；② hash 不一致 409 且零 trial 零 run；③ 覆盖冻结字段（日期/票池/lookback）400 且 trials 计数不变；④ 预算耗尽 409 `trial_budget_exhausted`（agent 侧与 owner 直连各验一条，另验 owner replay 多传字段 400 `invalid_params`）；⑤ 无凭证 401 / 未装配 503，**另起带真 `JWT_SECRET` 的变体栈**验 401 / 403（`insufficient role`）/ service 200，验完还原并复验；⑥ 无 `protocol_ref` 标 `legacy_unfrozen` 且不写 `research_context`；⑦ 登记先于执行（`run.research_trials.created_at` < `ai.experiments.created_at`）；⑧ 写回失败判失败 + `degraded.research_context=failed`（含注入 PG 触发器的真库腿，删除后复绿）。完整证据、破坏验证与没跑项见 `reports/v2/M0-01/mutation.log` 的 C2 节。
- **⑦ C2 发现但未修的缺陷 / 限制（交接 C3）**：(a) orchestration `internal/plan/walkforward.go` `SplitWindows` 与 core `pkg/backtest/walkforward/walkforward.go` `buildWindowsWithGap` 在 **purge>0** 时窗口切分不一致（前者把 purge+embargo 当训练窗后的空隙，后者缩短训练窗只插 embargo）⇒ replay 500 `core-issued window lock does not cover the locally split windows`；purge=0 时两边一致，本轮用 purge 0 / embargo 2 的协议完成场景 ①。属 orchestration/core 两仓，**本仓不代改**。(b) `run.research_trials.agent_run_id` / `run_id` 至今为空——owner replay 请求体只收 `idempotency_key` / `trial_id`，关联只能靠 `idempotency_key = <agent_run_id>#<seq>`。(c) 第 3 阶段之前失败的尝试已登记 trial，但不写 `params.research_context`（无坐标可写），预算照扣。(d) agent → core 回测腿被 `WithInsecureLoopback` 拦下（本栈未给 analysis-service 配 service token），本轮只验到「登记 → 写回坐标」。(e) `base_run_spec` 成本/种子在 agent 请求里仍无对应字段（无可拒绝项）。(f) 种子 `market.stocks` 与 ev44 夹具 43/50 不一致导致 `universe_unavailable`，已拍板留 C3 重生成 universe，本轮未改数据、未放宽判据。
- **⑧ 本轮没跑**：`-race`（本机 Windows 无 gcc）、覆盖率门、CI、跨仓 contracts conformance。

### AGENT-V3-M0-RESEARCH-CONTEXT-CONSUME · agent 侧 `ResearchContext` 消费 + agent→core 回测腿真跑通 [P1] ✅ 2026-12-07

> 来源：orchestration `docs/TASKS.md` 的 M0 剩余 ③「agent 侧 `ResearchContext` 消费（他仓）」；设计口径 `tellurion-docs:docs/design/v3-0-m0-implementation-design.md` §2.5 / §7.4（冻结值是重放唯一来源；legacy 保持行为但不可晋级）。

- **① 目标**：(a) 让 agent→core 回测腿在真栈**真鉴权**下真跑通（C2 只验到「登记 → 写回坐标」）；(b) 补研究坐标的**读回消费**路径 —— 落库的行按三态可读，legacy / 漂移 / 冻结三者可分。
- **② 回测腿的三个真实阻塞与处置（全部实测）**：
  1. **凭证**：agent 的 `WithInsecureLoopback` 拒绝「非 loopback 且无凭证」。`.env` 里**没有** agent↔core 服务令牌（只有 `AI_API_KEY` / `AI_API_URL` / `AI_MODEL` / `TUSHARE_TOKEN` / `DATABASE_PASSWORD`），基线栈 `JWT_SECRET` 运行期为空（第 3 态 open-access）。处置：给 core 打开**真鉴权**，用 core 仓自带签发入口 `tools/issue_service_token.go` 给它的三个调用方（ai-service / orchestration / analytics）各签一枚 `capabilities=run:read,run:execute` 的服务令牌；**未伪造、未绕过**（无凭证直连 core 实测 401，带令牌通过）。
  2. **`initial_capital`**：core 自 AD-3 起必填（未填与 0 都 400），agent 的 `BacktestRequest` 没有这个字段 ⇒ 协议轮次与 legacy 轮次的回测**全部**失败。处置：两个请求体补字段；协议轮次取冻结的 `base_run_spec.initial_capital`（ctx 传递），legacy 轮次用部署默认 1e6（与本仓 YAML 默认、core 旧默认同值）。
  3. **`locked_params`**：core 自 V-40.P2 起缺锁即 400 `params_unlocked`（`fill_timing` / `slippage_rate` / `commission_rate` 三键全必填）。处置：协议轮次**原样声明冻结值**；技能显式声明的锁优先；都没有就保持 nil（可见的 400，不代填自述的锁）。
- **③ 消费读面（新增端点）**：`GET /api/explore/runs/{runID}/research-contexts` —— 读 `ai.experiments` 的 `params->'research_context'`（原样 JSONB + 「键在不在」分开取），交 `pkg/ai/research.Consume` 判三态：`present`（契约 `ParseResearchContext` 严格解码 + `Validate` 通过，`promotable=true`）/ `legacy_unfrozen`（键不存在，不可晋级）/ `invalid`（键存在但读不懂 ⇒ 账本漂移，原文进 `reason`，**不降级成 legacy**）。未装配或读库失败 ⇒ 503 `research_context_unavailable`，不给空数组冒充「没有坐标」。
- **④ 落点**：`pkg/aistore/research_context.go`（`ListResearchContexts`）、`pkg/ai/research/consume.go`（`Consume` / 三态 / `Promotable`）、`cmd/ai/handlers_explore_research_contexts.go`（端点 + 装配）、`pkg/ai/client/backtest_client.go`（两个请求体的 `initial_capital` + `WithInitialCapitalInContext` / `WithLockedParamsInContext`）、`cmd/ai/http_runner.go`（`RunnerOption` 部署默认 + ctx 优先）、`cmd/ai/handlers_explore.go`（协议轮次把冻结本金与冻结锁放进 ctx）。
- **⑤ 判据**：`go test ./pkg/ai/research -run TestConsume -count=1`；`go test ./cmd/ai -run 'TestResearchContexts|TestHTTPBacktestRunner_' -count=1`；`go test ./pkg/ai/client -count=1`（含 `TestRunBacktest_RequestMatchesCoreContract` 键集合与 `TestWire_WalkForwardRequestSnakeCaseAndTriState`）。
- **⑥ 破坏验证（N1~N5，改坏 → 真红 → 逐字节还原 → 复绿，SHA256 三态见 `reports/v2/M0-01/mutation.log` 的「M0 补做」节）**：N1 缺键判 present；N2 invalid 降级成 legacy；N3 读库失败降级成 200 空数组；N4 忽略 ctx 里的冻结锁；N5 忽略 ctx 里的冻结本金。
- **⑦ 真栈证据（隔离栈 `tellurion-c3`，core 全闸 + 真实服务令牌）**：协议 `c3-real-replay-e2e-20261207120943/v1`（hash `fd0b2f30…`）→ run `d29c2974-2d81-4c85-a140-384ab61a890e`：**attempt `ok=true`**、`experiment_id=12`、`sharpe=-1.2106914844691665`、`research_context.trial_id=055bcbeba67fc01f2acb96da105928f5`；core 侧 `backtest_id=475c1d46-…` 实跑；DB `ai.experiments` id=12 `has_rc=t` / `registration_mode=retrospective_replay`。读面实测三态：present（exp 12，`promotable=true`）/ legacy_unfrozen（C2 的 run `4c84c67c-…`，exp 4，`promotable=false`）/ 未知 run `count=0`。
- **⑧ 如实边界（本轮未修 / 未跑）**：(a) **legacy 轮次的回测仍跑不通** —— core 要求 `locked_params`，legacy 没有冻结口径可声明；本轮不代填。需裁决 legacy 轮次的锁值来源（部署配置声明 / 技能声明 / 显式拒绝）。(b) agent 实际跑的是 `expression_template`，**不等于**协议冻结的 `base_run_spec.strategy=momentum` —— 冻结的策略标识在 agent 侧未被消费（`CheckOverrides` 只覆盖日期/票池/lookback/预算）。(c) 协议冻结的 `commission_rate` / `slippage_rate` 现由 agent 声明进 `locked_params`，但 core 的 `POST /api/backtest` 契约**没有**成本字段，实际生效值仍来自 core 部署配置；`seed` 无处可发。(d) core 开全闸后，orchestration 的 OOS 证据腿读 `GET /api/backtest/{id}/report` 被能力闸拒（`no_capability_for_route`：该路由不在 core 分析面能力表内）——属 core 路由能力表缺口，本仓不代改。(e) `-race` 与覆盖率实测数字见 `reports/v2/M0-01/mutation.log` 同节。

### AGENT-DEFECT-WIRE-JSON-TAG · 参与 wire 的结构体无 json tag ⇒ 字段静默消失、对端按默认值跑 [P1] ✅ 2026-12-04（消费侧收口；contracts 守卫 v0.15.0 起随 pin）

> 需求单 `CONTRACTS-REQ-01`（`docs/requests/CONTRACTS-REQ-01-wire-json-tags.md`）· 发现于 contracts 升 v0.14.0 时

- **① 缺陷事实（发现于 2026-12-01，升 `tellurion-contracts v0.11.0 → v0.14.0`）**：`domain.WalkForwardParams` 在 v0.12.0 及以前**没有 json tag**，agent 直接序列化契约类型，wire 键因此是 Go 字段名（`TrainDays` / `TestDays` / `StepDays`）；core 的解码 DTO 只认 snake_case（`train_days` 等），未知键被静默忽略，四个窗口参数全部落零 → core 回落默认 250/60/60。**没有任何报错、没有日志、没有非零退出**，只有「参数没生效」这一结果。
- **② 影响**：`walk_forward_validate` 工具的自定义窗口参数**从未生效**（升级前每次实际都按 250/60/60 跑）；`pkg/ai/client/walkforward_client_test.go` 与 `cmd/ai/http_runner_test.go` 当时还把 `TrainDays` 当正确形状钉住，等于把坏行为固化成断言。contracts v0.13.0 补 tag 后，agent 于本仓 `2bdfd81` 升级 pin、改钉 `train_days`，行为才真正修复。
- **③ 判定口径**：这类失效的判据不是「有没有报错」（不会有），而是三问——(a) wire 键是否由显式 tag 决定，而不是由字段名拼写决定；(b) 对端按同一份类型还是自建 DTO 解码（自建 DTO 时字段名必须逐字对账）；(c) 有没有守卫能在**构造期**挡住「无 tag 结构体被序列化」。三问里只要 (c) 缺位，同类缺陷在别的结构体上仍会复发。
- **④ 交接给谁**：`tellurion-contracts` 按 `CONTRACTS-REQ-01` 落地「wire 结构体必须带显式 json tag + 序列化守卫」；本仓不代改该仓，也不在 agent 侧复制一层镜像 DTO（那只是把漂移藏起来）。
- **⑤ 验收**：contracts 侧守卫测试命中真实用例（不是零匹配绿），且破坏验证「新增一个无 tag 的 wire 字段 ⇒ 红」成立；本仓随后升 pin 并在消费侧复用该守卫口径。
- **⑥ 重开条件**：contracts 发布带守卫的版本（或给出明确的「哪些结构体不进 wire」白名单规范）→ 本仓升 pin、在 `pkg/ai/client` 的序列化点补一条同口径断言。
- **⑦ 消费侧收口（2026-12-04）**：重开条件已满足——contracts 守卫于 **v0.15.0** 发布（`conformance/wire_tags_test.go` 的 `TestWireStructsHaveJSONTags`），本仓 pin = `v0.17.0`（`go.mod:11`），模块缓存内该守卫文件实测存在。本仓在消费点补 `pkg/ai/client/wire_contract_test.go`：① 请求体每一层键集合**精确**（`walk_forward_params` 四键、`purge_embargo` 两键、顶层键），结构与期望清单的差异逐项点名；② 结构层出现首字母大写的 Go 字段名键（`TrainDays` / `WalkForwardParams` / `PurgeDays` …）即红；③ 窗口四字段按 v0.17.0 三态逐项断言（未提供 ⇒ `null` 且键仍在、显式 0 ⇒ `0`、正常值 ⇒ 数字），值比对用 `present` 判定，缺键直接报错；④ 反射腿复查 `domain.WalkForwardParams` 的 json tag 显式、键名与登记表一致、无 `omitempty`，并要求导出字段数与登记表一致（新增字段必须同步守卫）。另有 `TestWire_GuardCatchesGoFieldNames` 用缺陷当时的形状（`TrainDays` + 缺 `min_train_days`）自检断言非空转。判据 `go test ./pkg/ai/client -run 'TestRunWalkForward|TestWire' -count=1 -v`；破坏验证两条（`purge_days` → `PurgeDays`、`walk_forward_params` → `WalkForwardParams`）改坏即 `EXIT=1`、逐字节还原后 `SHA256` 与改动前一致且 `EXIT=0`，见 `reports/v2/AGENT-DEFECT-WIRE-JSON-TAG/mutation.log`。边界：不改 contracts 类型、不复制镜像 DTO；contracts 仓自身守卫的破坏验证由该仓负责。

### AGENT-V2-W0-INTENT-ISOLATION · 工具入参执行前拒绝可执行载荷 [P0] ✅ 2026-12-01（`b7ad3ff`）

- **① 背景与依据**：`tellurion-docs:docs/design/v2-0-implementation-design.md` §2.2 W0 的 `I-V02.P6`（模型输出隔离）；口径与 contracts `domain.IntentEnvelope` 的拒绝式校验一致（控制面只承载结构化字段）。
- **② 落点**：`pkg/ai/tools/sideeffect.go`（特征表 + `CheckToolPayload` + `PayloadViolation`）、`pkg/ai/tools/registry.go`（闸门在 `Registry.Execute`，唯一生产执行入口）、`pkg/ai/tools/errors.go`（`ErrExecutablePayload`）、`cmd/ai/handlers_tools.go`（400 `EXECUTABLE_PAYLOAD`）；`docs/api-schema.md` / `docs/dataflow.md` 同步错误码与 fail-closed 落点。
- **③ 判据**：`go test ./pkg/ai/tools -run TestNoExecutablePayload -v`（14 子用例；「命中即不落副作用」用带调用计数的 fakeTool，**先断言计数 0 再断言错误**）。
- **④ 裁决**：检测是**特征串拒绝式**，不做完备注入检测（base64 / 跨字段拼接 / 近义词可绕过，边界写在注释里）；闸门只覆盖经 `Registry.Execute` 的调用，直连 `Tool.Execute` 不在闸门内（已登记为残留）。
- **实测**：`go build/vet/test ./... -count=1 -p 1` 全 0；总覆盖 65.1%（门 60%），`pkg/ai/tools` 93.8%。
- **⑤ 证据**：`reports/v2/E-V02-1/mutation.log`（把闸门改成只记日志继续执行 ⇒ exit 1，红在副作用计数断言；还原 SHA256 一致后 exit 0）。

### AGENT-COPILOT-WORKING-DIR · 容器里 `copilot.working_dir` 为空，代码生成必被沙箱拒绝 [P1] ✅（2026-12-12，形态 B）

- **① 目标**：给容器形态的 copilot 一个**满足四条底线的构建沙箱**（每作业独立目录、路径不逃出沙箱根、跑完清理、命令白名单），让 `POST /api/copilot/generate` 能走到 build 腿；不是只填一个路径。
- **② 上下文（2026-11-11 取证，结论：同进程方案不够）**：
  - 生成物**不执行**：`pkg/copilot/copilot.go:151-157` 明确生成代码是可审阅 artifact，本地只有 staticcheck + `go build` 两道门；但 `go build` 本身是处理不可信输入的复杂工具。
  - 目录/清理：`copilot.go:494-499` 用 `os.MkdirTemp("", "copilot-*")` + `defer os.RemoveAll`，崩溃会遗留、无启动期清扫；`working_dir` 只作 `BuildExecutor.Run` 的 cwd（`:568`），不是写入目录。
  - 沙箱能力（kit v0.2.0 `sandbox/runner/runner.go:39-74`）：✅ 墙钟超时 / 内存 / POSIX CPU 秒 / 进程组；❌ **网络出网隔离** / ❌ **文件系统 chroot** / ❌ **syscall 过滤**；staticcheck 是正则，不是边界。
  - **命令白名单不存在**：runner 无 Allowlist/LookPath 策略，命令由调用方给；`BuildExecutor` 接口没有 env 参数，kit 的 `Options.Env`（`runner.go:218-224`）被接口丢掉，因此 `GOCACHE` / `HOME` / `GOTMPDIR` 无法收进作业目录——「路径不逃出沙箱根」从接口层就不成立。
  - **运行时镜像没有 Go 工具链**：`Dockerfile` 运行阶段是 `alpine:3.19`，即使填了 `working_dir`，`go build` 也是 `executable file not found`；compose 的 `ai-service` 无卷、无 tmpfs、无 `user:`（root）。
  - 配置层可用：`cmd/ai/lifecycle.go:58-59` 有 `AutomaticEnv` + `.`→`_`，`COPILOT_WORKING_DIR` 能覆盖 `config/ai-service.yaml:67-72`；空值 fail-closed 语义正确。
- **③ 要求（选定 B：容器化构建沙箱，本轮不实现）**：① 独立 build-runner 容器：无网络、工具链与模块缓存只读挂载、仅作业目录可写、非 root、沿用超时/内存/CPU 限制；② ai-service 通过受限协议提交源码、取回编译结论，**不把 Go 工具链装进持有 DB 口令与 AI key 的 ai-service 镜像**；③ 每个作业在沙箱根下建独立目录，源码/产物/GOCACHE/HOME/TMP 全在其中，跑完删除并做启动期遗留清扫；④ 命令白名单只允许 `go build` 的固定 argv 形状；⑤ 启动日志点名生效的沙箱根与 runner 地址。
- **④ 约束与非目标**：不改 `pkg/copilot` 的 fail-closed 语义（缺目录/缺 runner 就拒，不降级成「随便找个目录」）；不在 ai-service 镜像里加 Go 工具链；不引入服务发现。
- **⑤ 验收**：真栈 `POST /api/copilot/generate` 终态 `succeeded` 且产物只能在沙箱目录内看到；破坏验证四条：① 清空工作目录 ⇒ 仍 `sandbox_rejected` 且文案点名 env/配置键；② 构造 `../` 路径 ⇒ 被拒；③ 沙箱内 `curl`/`wget` 外网 ⇒ 失败；④ 作业结束后目录被清、崩溃遗留由下次启动清扫。
- **⑥ 边界**：配置面在 `config/ai-service.yaml` 与统一 compose 的 `ai-service`；沙箱 runner 镜像/协议归本单；生成链路其余部分（建定义 → 传源码 → 产物载体）归 `pkg/ai/client`。
- **否决 A（每作业临时目录 + 同进程）**：四条底线今天有两条做不到（无命令白名单、env 传不进去导致构建写在沙箱根外），runner 也明确无网络/FS 隔离；补齐它要把 Go 工具链装进网络面服务，攻击面反而更大。
- **否决 C（禁执行、只产出代码）**：最安全，但拆掉 ADR-007 的编译门，Copilot 价值缩水；仅作为 B 不可落地时的退路。
- **退出条件**：① 若目标环境明确不允许容器运行时，退回 A，但必须先满足「`BuildExecutor` 支持 env + 作业目录内 GOCACHE/HOME/TMP + 命令白名单 + 启动期清扫」四条，任一条不满足继续停在 fail-closed；② 若 B 在目标环境不可落地，改 C，并把 `/api/copilot/generate` 终态从 `sandbox_rejected` 改为明确的 `code_ready_no_build`、删除 build 相关配置键，不留「看起来能编、实际没编」的中间态。
- **重开条件**：目标部署环境提供容器运行时（Docker 套接字或等价隔离原语），且主任决定继续投入 Copilot 的编译门；或环境明确不允许容器运行时、转而接受 C 的退路。
- **审查复核（2026-11-11，不另立单）**：全面审查 W4（A-2 沙箱）独立复核四条底线缺口属实，与本条前提一致；见 ODR-071（`tellurion-docs:docs/archive/odr/odr-071-audit-wave4-agent-ai-risk.md`）。去重：不新建任务，以本条为唯一落点，维持 ⛔。
- **复核（2026-11-12，挂起任务处置批次，维持 ⛔）**：本机 Docker 实测可用（engine 29.9.3，`docker version` EXIT=0）——**重开条件的环境半条已满足**；剩余唯一前置 = 主任的投入决策（继续 B / 接受 C 退路 / 维持挂起）。两条事实更新：运行镜像仍 `alpine:3.19` 无 Go 工具链（builder 已 `golang:1.26.11-alpine`）；kit 已 `v0.5.0`，原 ② 引 `v0.2.0` 的 runner 行号，施工时按新版重核四条底线缺口。
- **复核（2026-11-30，维持 ⛔）**：环境半条仍满足（Docker 引擎在跑，本机 10 个容器 healthy）；**决策半条仍空缺**——主任未就「继续投入 Copilot 编译门 / 接受 C 退路」给出裁决，且 v2.0 目标架构全文 **0 处**提及 Copilot（`grep -i copilot docs/design/v2-0-target-architecture.md` 空），说明它不是 v2.0 的前置能力。⇒ 维持 ⛔，不自作主张解挂。

- **更新（2026-12-10，随 `CORE-AI-GEN-WASM-CARRIER` C2 收口）**：② 里「`BuildExecutor` 接口没有 env 参数」已作废 ——
  `pkg/copilot` 的 `Run` 现在接收显式 env，本地门固定 `GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0` +
  每作业 `GOCACHE`，并优先使用 `copilot.wasm_working_dir`（空模块）编译零 import 的 ABI 源码。
  但**本条维持 ⛔**：那只是「CI / 开发机上形状一致」，运行镜像仍无 Go 工具链，容器内启用仍取决于本节 ③ 的容器化沙箱。

- **落地（2026-12-12，选定 B，随 `CORE-AI-GEN-WASM-CARRIER` 阶段 4）**：
  - 新增 `cmd/buildsandbox`（agent）：只接 `POST /v1/exec`，白名单 `go build`；绝对路径必须落在
    `-work-root`（默认 `/work`）内；`-toolexec` / `-exec` / `-overlay` 一律拒；env 只透传
    `GOOS/GOARCH/CGO_ENABLED/GOCACHE/GOMODCACHE/GOPATH/GOFLAGS/HOME/TMPDIR/PATH`；
    kit runner 30s / 1GiB / 25 CPU 秒。判据 `TestValidate_Whitelist`（9 条拒绝腿）+ `TestValidate_MissingDir`。
  - 新增 `pkg/copilot/remote_executor.go`：`RemoteBuildExecutor` 实现原 `BuildExecutor` 接口
    （调用点零改动），非零退出映射为 error、`timed_out` 映射为 `ErrRemoteBuildTimeout`；
    `BuildCopilot` 在 `COPILOT_BUILD_SANDBOX_URL` 非空时切到远端执行器，空则保持本地 runner。
    判据 `TestRemoteBuildExecutor_*` 三条。
  - 新增 `Dockerfile.buildsandbox`（golang:1.26.11-alpine + 构建期预热模块缓存，无出网可用）
    与 core 的 `deploy/compose/copilot-sandbox.override.yml`（internal 网络无出网、`read_only`
    根、`cap_drop: ALL`、`no-new-privileges`、共享 `/work` 卷）。
  - **与 ③ 的偏差（如实登记）**：沙箱进程仍以 uid 0 运行。作业目录由 ai-service 以 root 创建且
    为 0700，降权到其他 uid 会读不到源码；改用「只读根 + 无出网 + 全部 capability 丢弃 +
    命令白名单 + 资源限额」收敛。**启动期遗留清扫未做**（copilot 仍靠 `defer os.RemoveAll`），
    崩溃遗留登记为残留。
  - **真栈暴露与修复（2026-12-12，随阶段 5 端到端）**：容器里 ai-service 的进程环境含
    `HOSTNAME` / `DATABASE_PASSWORD` / `AI_API_KEY`，而 `wasmBuildEnv` 原先把整个
    `os.Environ()` 交给远端执行器 → 沙箱白名单 400（`rejected: env HOSTNAME is not allowed`），
    生成腿三次尝试全部 `build_failed` 且 chain 的 `build_error` 为空。两处修复：
    ① `wasmBuildEnv` 只透传沙箱白名单内的 `HOME/PATH/TMPDIR/GOPATH/GOMODCACHE` + 五个
    wasm 覆盖项（secret 不再跨界）；② 构建失败时 `buildErr` 在 stderr 为空时回落
    `err.Error()`，拒绝原因不再被吞。判据 `TestWasmBuildEnv_OnlySandboxAllowlistedKeys` /
    `TestCopilotService_Run_BuildFailureKeepsExecutorReason`（破坏验证见 commit）。
    ③ 沙箱侧再补一条：请求里的 `PATH/HOME/TMPDIR` 一律丢弃，由沙箱用镜像环境重建
    （`baseEnvKeys` / `baseEnv`）——调用方容器的 PATH 没有 `/usr/local/go/bin`，
    转发后构建报 `go: exec: line 6: go: not found`。判据 `TestValidate_DropsBaseEnvKeys`。
  - 本条状态改为 ✅（真栈验收在 `CORE-AI-GEN-WASM-CARRIER` 阶段 5 记录）。

### CORE-AI-GEN-WASM-CARRIER-C2 · 生成目标与本地编译门收敛到 wasm ABI [P2] ✅（2026-12-10）

- **① 目标**：Copilot 生成的是 wasm 台阶的源语言（host ABI `on_bar/2`），本地编译门用
  `GOOS=wasip1 GOARCH=wasm` 编译**同一种形状**，而不是 core `strategy.Strategy` 形状。
- **② 做了什么**：`pkg/ai/prompts.go` 换成 ABI v2 模板（`package main` + 空 `main`、零 import、
  五个 `//go:wasmimport env` 标量、三个 `//go:wasmexport` 入口 `initialize` / `on_bar` / `finalize`、
  权重语义 `-1` 不动 / `0` 清仓 / `(0,1]` 多头）；
  `pkg/copilot` 的 `BuildExecutor.Run` 增加 env，构建目录优先 `copilot.wasm_working_dir`；
  `cmd/ai/builders.go` 透传到 kit `runner.Options.Env`；`config/ai-service.yaml` 的
  `abi_version` 改 `on_bar/2`、`toolchain` 明写 `tinygo 0.34.0`，新增 `config/copilot-wasm/go.mod`。
- **②b 2026-12-10 C5 订正**：导出名原为 `OnBar`，而 core 宿主按 `on_bar` / `initialize` / `finalize`
  调用 —— 真栈实测「制品加载成功但 `initialize` 找不到」。模板与 client 的 `entry` 缺省
  （`config/ai-service.yaml: strategy_asset.entry`）一并改为 `on_bar`；TinyGo 0.34.0 实测接受
  任意导出名（`-target=wasm-unknown` 编译通过，产物 703 B）。
- **③ 判据**：`go test ./pkg/ai -run 'TestSystemPrompt|TestPromptTemplate'`（模板在 wasip1 下真编译通过，
  无 Go 才 skip）；`go test ./pkg/copilot -run TestCopilotService_Run_BuildUsesWasmABIEnv`。
  破坏验证（独立 worktree）：摘掉 `GOOS/GOARCH` ⇒ 前者红；把模板的 `func main() {}` 改坏 ⇒ 编译腿红。
- **④ 边界（未解决，不虚报）**：运行镜像 `alpine:3.19` 无 Go 工具链，本地门只在 CI / 开发机生效；
  生产启用仍依赖 `AGENT-COPILOT-WORKING-DIR` ③ 的容器化构建沙箱。TinyGo 权威编译的模板兼容性
  已由 core `CORE-AI-GEN-WASM-CARRIER` C5 于 2026-12-10 真栈实测通过
  （`tinygo/tinygo:0.34.0 -target=wasm-unknown`，产物 703 B，两内核均 completed）。
- **④b 2026-12-10 补记（资产编译已接回，C6）**：④ 说的是**本仓 Copilot 的本地预检门**
  （运行镜像无 Go 工具链），它不变；「登记后拿不到 artifact_hash」这条链已由 core
  `CORE-AI-GEN-WASM-CARRIER` C6 修好 —— `tellurion-strategy:Dockerfile.service`
  （`tinygo/tinygo:0.34.0` 基底 + `cmd/compiler` + **构建期**生成 `/app/toolchains.lock`）
  让 `POST /api/strategies/{id}/build` 返回 202 并真产出产物（不再是 503 `compile_unavailable`）。
  本仓新增活栈腿 `pkg/ai/client/live_register_test.go`：`STRATEGY_ASSET_LIVE_URL` 为空即 skip，
  设置了就走真三步（create → source → build 轮询到终态），断言服务端签发的
  `version_hash` / `artifact_hash` 都是 64 位 hex。2026-12-10 真栈实测
  `strategy_id=st_19d090d10306647512bbf03af5b466c6`、`artifact_hash=0c93dc8b…cdf83a9`，
  1.03s PASS。跑法：`STRATEGY_ASSET_LIVE_URL=http://localhost:8090 go test ./pkg/ai/client -run TestLiveRegister -count=1 -v`。
- **⑤ 重开条件**：容器化构建沙箱落地（`AGENT-COPILOT-WORKING-DIR` 解⛔）时，把本地门从 wasip1 预检
  扩展到「与资产服务同一个 TinyGo 镜像」。

#### 2026-11-13 五角审查 · 档 2（产品设计）

### AGENT-S2-HYPOTHESIS-SOURCE · S2 因果来源字段（`hypothesis_source`）落地 [P2] ⏸ 维持挂起（2026-11-13 已裁决：等 S1 出口）

> 档 2（产品设计）· 来源：01-product-design P2-1（"确实缺功能"分支）· 顺序 2-4 · 依赖：`tellurion:CORE-S1-EXIT-EVIDENCE` 达成且主任启动 S2

- **① 目标**：为实验/假设补 `hypothesis_source`，使因果解释可追溯，满足 S2 出口判据。
- **② 上下文**：12 仓 grep 零命中；`ROADMAP.md:40`/`:73` 把 `hypothesis_source` 列为 S2 出口；当前 S1 尚未达成，S2 未开始。性质 = **确实缺功能**，不是"能力已具备未暴露"，因此不在 S1 阶段抢跑。
- **③ 要求（S2 启动后）**：① 定义字段形状（来源类型 / 证据指针 / 置信说明）——**形状由 S1 出口后的真实探索数据决定，现在不预冻结**；② 写入实验记录与 `api-schema`，消费侧可读回；③ 只记录来源，不做"自动因果推断"。
- **④ 约束与非目标**：不在 S1 出口前开工；不发明因果算法；不改 ADR-041 冻结的验证器语义。
- **⑤ 验收**：一次探索轮次能写入并读回 `hypothesis_source`；空值语义明确（未知 ≠ 空字符串）；契约三侧一致；破坏验证 = 去掉字段 ⇒ 契约测试红。
- **⑥ 边界**：agent 数据模型 + `docs/api-schema.md`；core 反代与 UI 展示届时另立单。
- **重开条件**：`CORE-S1-EXIT-EVIDENCE` 达成，且主任明确启动 S2。**S2 启动时另立施工单，并配一条 ADR 记录「来源词表 + 空值语义」**（不在本单内预埋）。
- **最近复核（2026-11-30）：不成立**。只读复核 core 台账：`CORE-S1-EXIT-EVIDENCE` 仍 ⏸（等隔离全栈 + LLM 配额 + 授权消耗）；主任未下达启动 S2 的指令 ⇒ 两条前置都未满足，维持 ⏸。

**复核（2026-11-13，主任裁决维持挂起 — ODR-074 D9）**：
- **裁决**：维持 ⏸，等 S1 出口；重开条件不变。**不砍字段**（S2 的语义就是因果来源）、**不抢跑**（S1→S2 顺序）、**不预冻结形状**（来源类型词表 / 证据指针 / 空值语义由真实探索数据定）。
- **实测订正（间接阻因已失效）**：ADR-0002 语境下"漂移对拍要求列集一致 ⇒ 加不了列"**已不成立** —— core 七表遗留 DDL 于 2026-11-10（`SVC-CORE-AI-RETIRE`）删除，`TestSchema_ColumnsMatchCore` 随之退场（`pkg/aistore/schema_core_drift_test.go`；见 `docs/db-schema.md:38`），现行为 `TestSchema_RetiredCoreTablesAreGone`；`ai.*` 列形状以本仓 `pkg/aistore` 的 `Statements()` 为运行时真值（`docs/db-schema.md:13`）。**加列技术上已解锁，阶段门（S1 出口）是唯一阻因**；S2 启动时不得再误判为阻塞。
- **依据**：`tellurion-docs:docs/archive/odr/odr-074-rulings-on-nine-suspended-tasks.md` D9；决策材料 `tellurion-docs:docs/reviews/2026-11-13/decision-materials-suspended-9-2026-11-13.md` §9。

#### 2026-11-13 五角审查 · 档 3 / 档 4（已收口）

> `AGENT-PROBE-HEALTHZ` / `AGENT-README-DEPENDENCY-WORDING` / `AGENT-CI-GATES` 均 ✅（2026-11-13），原文与施工记录在归档「2026-11-13 收口」节，索引见归档顶部检索表。

#### 2026-11-30 v2.0 门禁任务单（P1b 已收口）

> 来源：`tellurion-docs:docs/design/v2-0-target-architecture.md` §4/§6。本仓目标增量 = 维持 Hermes 单一编排、复用 5+1 验证并完整计数；按痛点接入可选粗筛；按门禁评估旁路 challenger。
>
> `AGENT-V2-P1B-REDUNDANCY-EXISTING` 已 ✅（2026-11-30）——原文与施工记录在归档「2026-11-30 收口」节，索引见归档顶部检索表。
>
> 另：`AGENT-UNIVERSE-POOL-RESOLVE` 已 ✅（2026-11-30，core 数据面退役后的 universe 解析：别名 → data 时点成分 → 显式 `stock_pool`）——原文与施工记录在归档「2026-11-30 收口（core 数据面退役后的 universe 解析）」节。
>
> **跨仓依赖已解除（回指 core）**：`tellurion:CORE-BACKTEST-ASYNC-WRITETIMEOUT` ✅ 2026-11-30（core `cd02b6c`：长任务载体选异步，同步腿单请求写截止时间放宽到 10min 预算；真栈 300 只 × 20 日 200/144.7s）—— 本仓同步回测 300 只 × 11 日实测 66.4s 撞 core 服务级 `WriteTimeout=60s` 收到 `EOF`（run `18e12b2b-…` exp 27/28），该轮 e2e 区间因此收窄到 5 个交易日。依赖解除后本仓可恢复长区间用例，本仓不另立单。

> **不立项**：① **可选 Python / 向量粗筛** —— `ADR-042` 已生效（2026-11-30 授权代裁），边界已定（只读、只有淘汰权、5% 对照组、淘汰率闸），但**启用触发条件未满足**：D11 要求「单轮候选数 × 单候选精验成本 > 预算 50% 且连续 3 轮」或「同一 `dataset_snapshot_hash` 被 ≥2 run / ≥2 研究任务引用」，今天两条都没有实测证据。满足任一条件时**另立单**（不得以"补充说明"挂在本节）。② **旁路 challenger（P2b）** —— 未触发（需 P2a 通过 + 动态选包 ADR Accepted）。

**其余无未做 / 挂起 / 外部依赖项**（截至 2026-12-01；档 2 `AGENT-S2-HYPOTHESIS-SOURCE` ⏸ 维持挂起（2026-11-13 已裁决，等 S1 出口），`AGENT-COPILOT-WORKING-DIR` ⛔ 维持）。已收口单的正文、验收与施工记录全部在归档文件里；新增工作一律另立单，不得以「补充说明」形式挂在本节。





## 二、跨仓指针（不在本仓，勿双写）

| 事项 | 去哪 |
|---|---|
| core 侧消费面与数据/风控/通道边界 | `tellurion:docs/TASKS.md` |
| 契约形状与版本 pin | `tellurion-contracts:docs/TASKS.md` |
| 前端侧 | `tellurion-ui:docs/TASKS.md` |
