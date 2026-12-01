# V2.0 · V-41 交易委员会（agent 落点）· 登记

- 会话/任务：`I-V41.P1/P2`（角色与协议）、`I-V41.P4/P5`（经验库与跨轮次）、`I-V41.P3`（loop 证据门槛）
- 登记日：2026-12-01
- 文件域：`pkg/ai/debate/**`、`pkg/ai/memory/**`、`pkg/ai/loop/{loop,proposer,gate}.go`、
  `reports/v2/E-V41-1/mutation.log`、`reports/v2/E-V41-2/mutation.log`、`reports/v2/E-V41-3/mutation.log`、本文件
- 提交：`9e5c174`（入口）、`2990692`（门槛复检结论内论点）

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

- `E-V41-2`（`I-V41.P3`）— 未过门槛拒绝开跑并给理由：
  - `go test ./pkg/ai/loop -run TestDebateGate -v`：`带证据的结论准行并记下准入结果`（`Admission.Passed` / `Evidence` /
    `Verdict` 可追）/ `没有证据的结论拒绝开跑`（`errors.Is(err, ErrDebateGateClosed)`，理由含「结论不可下」「没有引用任何证据」，
    runner 调用次数 0）/ `角色越界一次就否掉整条结论` / `双方都带证据的未解分歧不能放行` / `有证据的反对结论拒绝开跑` /
    `没有辩论结论时如实记 Skipped 而不是通过`（`Admission.Skipped=true` 与 `Passed=true` 分开记）。
  - 破坏验证见 `reports/v2/E-V41-2/mutation.log`（三条：结论不可下当放行 / 门槛只提示不拒绝 / 门槛不复检结论内论点的证据）。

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

## 边界与未覆盖（如实登记，不合并声称）

- **`I-V41.P6`（tools 层禁下单/改风控）本轮不新增门禁**：本仓没有下单/改风控类工具；`tools.Classify` 对未登记工具
  fail-closed 为 `admin`（`TestClassify_FailClosed`），工具入参的订单指令类载荷由 `executablePayloadMarkers` 的
  `directive` 组拒绝（`TestNoExecutablePayload`）。辩论层另加一条：任何角色都不许发起 `override_risk` / `place_order` /
  `change_risk_limit`（`TestRoles/执行类动作在任何角色下都越界`）。**重开条件**：一旦本仓登记下单/风控类工具，必须先在
  `sideEffectRegistry` 显式定为 `admin` 并补「执行被拒绝」断言，否则 `E-V41-2` 的 P6 腿不得声称覆盖。
- **经验库首个切片是进程内存储**（`memory.NewStore`）。持久化需要 `ai.experiences` 表，按 `docs/db-schema.md` 变更流程走，
  本轮不动 schema；`Store` 的方法都带 `ctx`，接远端实现时不需要改签名。**重开条件**：需要跨进程复用记忆时，先落表与迁移，
  再补真库腿（`TestExperienceStore` 的进程内用例不足以证明落库）。
- **委员会结论的生产来源尚未接线**：`loop.Config.Debate` 目前由调用方给；handler 还不产出辩论结论，因此生产路径上
  `Admission.Skipped=true`（可见地「没门槛」，不是「过门槛」）。**重开条件**：handler 产出委员会结论后，把
  `Config.Debate` 接上并把 `Skipped` 从常态变成例外；接线前不得把 V-41 的准入判据说成已覆盖生产链路。
- **记忆只影响「理由与归因」，不改搜索结果**：`MemoryProposer` 不覆盖 `Params`。跨轮次经验改参数等于让旧市场状态替
  这一轮做决定；这条留在搜索层（`search.TPE`）与人的手里。
