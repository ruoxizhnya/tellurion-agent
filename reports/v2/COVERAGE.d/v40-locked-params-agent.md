# V2.0 · V-40.P2 回测参数锁 · agent 腿登记

- 会话/任务：`AGENT-V2-W5-SKILL-LOCKED-PARAMS`（设计 `I-V40.P2`；core 腿由 `tellurion` 仓同日落地）
- 登记日：2026-12-01
- 文件域：`pkg/ai/client/backtest_rejected.go`、`pkg/ai/client/backtest_client.go`、
  `pkg/ai/tools/lock.go`、`pkg/ai/tools/builtin/{backtest,locked_params}.go`、
  `pkg/ai/skill/host.go`、`cmd/ai/http_runner.go`、`reports/v2/E-V40-{1}/mutation.log`、本文件

## [T] 单测证据

- `E-V40-1`（**agent 腿**）— 回测参数锁：
  - `pkg/ai/tools/builtin`：`TestBacktestTool_LockedParamKeys` / `TestBacktestTool_RejectsWithoutLockedParams`（4 子用例）/ `TestBacktestTool_RejectsRunnerWithoutLockSupport` / `TestBacktestSkill_LockedParamsFlow` / `TestBacktestSkill_UnlockedSpecIsRefusedBeforeRequest`
  - `pkg/ai/client`：`TestRunBacktest_LockedParamsRejections`（3 子用例）/ `TestRunBacktest_SendsLockedParams` / `TestRunBacktest_UnknownRejectionCode` / `TestRunBacktest_ServerErrorIsRetryable`
  - 破坏验证见 `reports/v2/E-V40-{1}/mutation.log`（三条：锁值不下发 / 跳过锁定声明检查 / drift 并进 invalid）
  - core 侧同一 E-ID 的闸门验收在 `tellurion` 仓，不在本仓；本仓只登记 agent 腿，不合并声称 core 腿
