# V2.0 · V-40 Skill 契约（agent 落点）· 登记

- 会话/任务：`AGENT-V2-W5-SKILL-CONTRACT` / `AGENT-V2-W5-SKILL-REPRO` / `AGENT-V2-W5-SKILL-AUDIT`
  （设计 `I-V40.P1/P5/P6`；`I-V40.P2` 落 core、`I-V40.P3` 落 orch、`I-V40.P4` 落 analytics，三条 ⏸）
- 登记日：2026-12-01
- 文件域：`pkg/ai/skill/**`、`pkg/ai/tools/schema.go`、`pkg/aistore/skill_audit*.go`、
  `pkg/aistore/schema.go`、`reports/v2/E-V40-{2,3,4}/mutation.log`、本文件

## [T] 单测证据

- `E-V40-2` — Skill 契约与产物 schema：`pkg/ai/skill` 的 `TestSkillSpec`（11 子用例）+ `TestSkillRunHost`（14 子用例）；缺字段/锁定与输入同名/未知输入/覆盖锁定参数/产物缺字段均拒绝，且「拒绝发生在工具执行之前」用调用计数 0 断言；破坏验证见 `reports/v2/E-V40-2/mutation.log`。analytics 侧的 `SkillReport` schema 腿不在本仓（`I-V40.P4` ⏸）
- `E-V40-3` — 版本与复现：`pkg/ai/skill` 的 `TestSkillRepro`（7 子用例，含金标向量）；缺版本坐标报 `ErrNotReproducible`；破坏验证见 `reports/v2/E-V40-3/mutation.log`。**仅复现性腿**：同编号的宿主执行腿属 orch（`I-V40.P3` ⏸，`AGENT-V2-W5-SKILL-HOST-ORCH`）
- `E-V40-4` — 技能审计：`pkg/aistore` 的 `TestSkillAudit` + `TestSkillAuditTable_Declared`（真库腿 `TestStore_RecordSkillRun_Integration` 在隔离栈 `127.0.0.1:15432` 实跑 PASS）+ `pkg/ai/skill` 的 `TestSkillRunHost`（成败都留证、审计写不进去结果不交付）；破坏验证见 `reports/v2/E-V40-4/mutation.log`
