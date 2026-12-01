# V2.0 · V-41 交易委员会（agent 落点）· 登记

- 会话/任务：`I-V41.P1/P2`（角色与协议）、`I-V41.P4/P5`（经验库与跨轮次）、`I-V41.P3`（loop 证据门槛 +
  生产接线）
- 登记日：2026-12-01
- 文件域：`pkg/ai/debate/**`、`pkg/ai/memory/**`、`pkg/ai/loop/{loop,proposer,gate,committee}.go`、
  `cmd/ai/handlers_explore.go`、`pkg/aistore/{experience.go,schema.go,schema_test.go}`、`docs/db-schema.md`、
  `reports/v2/E-V41-1/mutation.log`、`reports/v2/E-V41-2/mutation.log`、`reports/v2/E-V41-3/mutation.log`、本文件
- 提交：`9e5c174`（入口）、`2990692`（门槛复检结论内论点）、`212ef12`（委员会生产接线 + 三态准入）、
  本提交（台账/证据/文档）

## [T] 单测证据

- `E-V41-1`（`I-V41.P1/P2`）— 角色越界拒绝 + 辩论记录留证：
  - `go test ./pkg/ai/debate -run TestRoles -v`：`分析/风控/反方可以提论点，主席不能` / `只有风控可以否决` /
    `执行类动作在任何角色下都越界`（覆盖 `override_risk` / `place_order` / `change_risk_limit` × 全部四个角色，
    拒绝理由逐条点名角色与动作）/ `未知角色与越界分开` / `越界论点被拒且不进结论`（论点带合法证据但动作越界 ⇒
    `Admitted` 为空、`Verdict=inconclusive`、结论证据为空）。
  - `go test ./pkg/ai/debate -run TestProtocol -v`：`没有证据的论点不进结论也不计票` / `模型自述不是证据`
    （`SourceModelClaim` 有独立拒绝分类）/ `只有摘要没有引用 ID 不算证据` / `无证据的反对票不改变结论` /
    `结论证据来自准入论点并去重定序` / `双方都带证据时留下未解分歧`（`Disagreement` 带双方 `Position` 与各自证据）。
  - 破坏验证见 `reports/v2/E-V41-1/mutation.log`（两条：去掉证据闸门 / 放开执行类动作与越权角色）。

- `E-V41-2`（`I-V41.P3`）— 结论未过门槛时结果不予交付，且三态互不可推（含生产接线）：
  - `go test ./pkg/ai/loop -run TestDebateGate -v`：`证据齐全的结论准行并记下准入结果`（`Admission.State=passed`、
    `Passed()=true`、`Skipped()=false`、`Evidence`/`Verdict` 可追，委员会只开一次会）/
    `没有证据的结论拒绝交付`（`errors.Is(err, ErrDebateGateClosed)`，理由含「结论不可下」「没有引用任何证据」，
    **尝试照常执行**：门槛在跑完后判，拒绝的是交付不是事实）/ `角色越界一次就否掉整条结论` /
    `双方都带证据的未解分歧不能放行` / `有证据的反对结论拒绝交付` / `手搓的结论不能夹带无证据论点`（结论由 JSON
    解出、没经过 `Conclude` 也复检）/ `未装配委员会是装配缺陷，不是没门槛`（`errors.Is(err,
    ErrCommitteeNotWired)`，runner 调用 0 次）/ `委员会没产出结论时按未开会处理，不得等于通过`
    （`State=not_convened`、`Skipped()=true` 且 `Passed()=false`）/ `零值 Admission 不是通过`
    （零值不属于任何三态）/ `产物被删掉后委员会判不了`（真委员会 + 没有落库坐标的产物 ⇒ 拒绝理由含「证据不齐」
    「回测结果引用」）。
  - `go test ./pkg/ai/debate -run TestCommittee -v`（生产委员会按真实产物投票）：`证据齐全才放行`（回测引用 +
    验证裁决 + 因子证据三席到齐 ⇒ `support`，三条证据 `Validate()` 通过且 `RefID` 非空）/ `删掉产物就判不了`
    （同一套规则下删掉回测产物 ⇒ `inconclusive`，再删验证裁决 ⇒ 理由同时点名两项）/ `坐标被抹掉不算证据`
    （`RefID` 为空 ⇒ 与没有产物同等）/ `模型自述不是证据` / `因子席缺席如实记` / `装配层缺席说明进理由`。
  - `go test ./cmd/ai -run TestExploreHandler -v`（生产接线）：`StartRunsToCompletion`（状态响应带
    `admission.state=passed`、`Skipped=false`、`Evidence` 非空）/ `CommitteeNotWired`（未装配 ⇒ 503「未装配」，
    且不注册任何 run）。
  - 破坏验证见 `reports/v2/E-V41-2/mutation.log`（五条：结论不可下当放行 / 门槛只提示不拒绝 / 门槛不复检结论内
    论点的证据 / 把「无委员会 ⇒ 通过」写回去 / 摘掉「必需证据缺失 ⇒ 无法评估」规则）。

- `E-V41-3`（`I-V41.P4/P5`）— 经验条目带 provenance 且过期/矛盾可检出：
  - `go test ./pkg/ai/memory -run TestExperienceStore -v`：`没有 provenance 不入库`（三种缺失形态，且坏条目不入库）/
    `成功与失败经验都可落库并带解释`（召回带回 provenance）/ `缺解释与缺 claim_key 也拒绝` /
    `过期条目被排除并如实报出`（`RecallResult.Expired`）/ `互相矛盾不得静默取最新`（同 `ClaimKey` 成功与失败并存 ⇒
    `Conflicts` 报出且两条都返回）/ `归因双向可查`（`DecisionsFor` / `EntriesFor`）/ `不能引用不存在的记忆，也不能空引用`
    （含同一决策改归属 ⇒ `ErrDecisionConflict`）。
  - `go test ./pkg/ai/loop -run TestMemoryInLoop -v`：`经验进入建议、假设与归因账本`（`Attempt.MemoryRefs` +
    `run#seq` 决策可反查）/ `读不到经验降级为无记忆`（写明降级原因，不阻塞）/ `没有任何可用经验时写明` /
    `矛盾经验同时带出并点名` / `归因写不进去就不开跑`（fail-closed）。
  - 破坏验证见 `reports/v2/E-V41-3/mutation.log`（四条：跳过 provenance / 过期静默丢弃 / 不检出矛盾 / 归因 fail-open）。
  - 持久化腿（`ai.experience` / `ai.experience_decisions`）：`TEST_DATABASE_DSN=<隔离栈> go test ./pkg/aistore -run TestExperienceStore_SurvivesRestart -v` —— 写入 → 关池 → 新池（模拟重启）召回，过期进 `Expired`、同 `ClaimKey` 成功与失败进 `Conflicts`（双方条目都返回）、`DecisionsFor`/`EntriesFor` 双向可查，四条拒绝路径（缺 provenance / claim_key / 解释、引用不存在记忆、改写归属）仍生效；破坏验证见 `reports/v2/E-V41-3/mutation.log` 的持久化节（过期拆分摘掉 / 矛盾检出摘掉，各一条）。

## 边界与未覆盖（如实登记，不合并声称）

- **`I-V41.P6`（tools 层禁下单/改风控）本轮不新增门禁**：本仓没有下单/改风控类工具；`tools.Classify` 对未登记工具
  fail-closed 为 `admin`（`TestClassify_FailClosed`），工具入参的订单指令类载荷由 `executablePayloadMarkers` 的
  `directive` 组拒绝（`TestNoExecutablePayload`）。辩论层另加一条：任何角色都不许发起 `override_risk` / `place_order` /
  `change_risk_limit`（`TestRoles/执行类动作在任何角色下都越界`）。**重开条件**：一旦本仓登记下单/风控类工具，必须先在
  `sideEffectRegistry` 显式定为 `admin` 并补「执行被拒绝」断言，否则 `E-V41-2` 的 P6 腿不得声称覆盖。
- **经验库已落持久化**（`ai.experience` / `ai.experience_decisions`，`pkg/aistore.ExperienceStore`），跨重启用新连接池验证；
  仍**不做**：过期条目的后台清理（只在召回时判定，不删行）、向量/全文检索、跨决策共享的引用子表。**重开条件**：需要按向量召回
  或需要 TTL 物理清理时另立单 —— 现在不要在「过期不删」上补一个定时任务，那会让「为什么当时这么判」失去证据。
- **内存实现 `memory.Store` 仍保留**：未连库的测试与离线场景用它，规则与持久化实现共用 `pkg/ai/memory` 的导出函数。
- **委员会已接生产（E-V41-2 的生产接线腿 / M4·M5），但门槛时点从「开跑前」移到「交付前」**：探索开跑时还没有任何回测/裁决/因子产物，
  开跑前要求「证据齐全」只能拿参数估计冒充或拒掉每一条新方向；因此委员会在循环跑完后读本轮产物开会，拒绝的是
  交付而不是事实（`Tries` 仍留在结果里）。**这是对 P3 原始时点的修正，不是取消门槛**：`Admission` 三态里
  `not_convened` 与 `rejected` 都不会交付，`skipped`/「未开会」永远不等于通过；未装配委员会时 `Run` 报
  `ErrCommitteeNotWired`、handler `Start` 返回 503。
- **真 OOS 结论不在探索链路产出**：`debate.Docket.OOS` 已留字段并会被委员会消费（`SourceValidation` 引用），但
  explore 的验证证据是验证器六维裁决（统计/稳健/偏差等），不是 walk-forward 报告 —— 后者需要显式 purge/embargo，
  工具层不代填默认值，本链路也不自动跑。**重开条件**：等 walk-forward 以显式区间参数接入探索链路，再把 OOS 报告
  作为 `Docket.OOS` 传入并把「无 OOS」从缺席升级为必需。
- **记忆只影响「理由与归因」，不改搜索结果**：`MemoryProposer` 不覆盖 `Params`。跨轮次经验改参数等于让旧市场状态替
  这一轮做决定；这条留在搜索层（`search.TPE`）与人的手里。
