# V2.0 · agent 存量证据登记（V-02 载荷闸门 / V-39 工具面）

- 会话/任务：门禁接入前的存量证据，由 `W1-00-EVIDENCE-GATE` 在**接入日 2026-12-01** 补登记
  （原会话只写了证据目录与日志，本仓当时没有 `COVERAGE.d/`，无处分登记）
- 本文件只做登记，不改这些条目的判据、结论与日志结论；日志文件名从 `mutation-agent.log`
  归一为门禁读取的 `mutation.log`，并按 R-E 补了「还原前后两处 SHA256 + 逐字节一致」缺项
  （补验段落写在各目录日志末尾，来源是独立 worktree 重跑，未重跑的轮次在段落里如实标注）

## [T] 单测证据

- `E-V02-1` — 越权/越界拒绝的 agent 腿（`I-V02.P6` 模型输出隔离）：`pkg/ai/tools` 的可执行载荷闸门，判据 `go test ./pkg/ai/tools -run TestNoExecutablePayload -v`（14 子用例，先断言工具调用计数 0 再断言错误）；破坏验证见 `reports/v2/E-V02-1/mutation.log`。设计 §3 里同编号的「三条越权路径」判据在 core 的 `pkg/decision`，不在本仓
- `E-V39-1` — 只读 Server 与越权矩阵：`pkg/ai/mcp` 的 `TestReadOnlyServer` / `TestCapability`，写工具拒绝、越权拒绝、超限阻断；破坏验证见 `reports/v2/E-V39-1/mutation.log`
- `E-V39-2` — schema 入参校验：`pkg/ai/tools` 的 `TestSchemaValidation`（缺必填/类型不符/未知字段拒绝，拒绝即副作用计数 0）；破坏验证见 `reports/v2/E-V39-2/mutation.log`
- `E-V39-4` — 工具调用审计与限额：`pkg/ai` 的 `TestMCPAudit`（成功与失败都留证、超限阻断也留证、审计写不进去则不算交付）；真库腿见同目录日志；破坏验证见 `reports/v2/E-V39-4/mutation.log`
