# V2.0 · V-40.P2 回测参数锁 · agent 腿登记

- 会话/任务：`AGENT-V2-W5-SKILL-LOCKED-PARAMS`（设计 `I-V40.P2`；core 腿由 `tellurion` 仓同日落地）+ `AGENT-V2-W5-VALIDATE-LOCKED-PARAMS`（同一 E-ID 的校验腿：L3/L4 公式校验发起的回测）
- 登记日：2026-12-01
- 文件域：`pkg/ai/client/backtest_rejected.go`、`pkg/ai/client/backtest_client.go`、
  `pkg/ai/tools/lock.go`、`pkg/ai/tools/builtin/{backtest,locked_params}.go`、
  `pkg/ai/skill/host.go`、`pkg/ai/agents/{validate,validate_l4,validate_lock}.go`、
  `pkg/ai/pipeline/discovery.go`、`cmd/ai/http_runner.go`、`reports/v2/E-V40-{1}/mutation.log`、本文件

## [T] 单测证据

- `E-V40-1`（**agent 腿**）— 回测参数锁：
  - `pkg/ai/tools/builtin`：`TestBacktestTool_LockedParamKeys` / `TestBacktestTool_RejectsWithoutLockedParams`（4 子用例）/ `TestBacktestTool_RejectsRunnerWithoutLockSupport` / `TestBacktestSkill_LockedParamsFlow` / `TestBacktestSkill_UnlockedSpecIsRefusedBeforeRequest`
  - `pkg/ai/client`：`TestRunBacktest_LockedParamsRejections`（3 子用例）/ `TestRunBacktest_SendsLockedParams` / `TestRunBacktest_UnknownRejectionCode` / `TestRunBacktest_ServerErrorIsRetryable`
  - 校验腿（2026-12-01，提交 `a2b2e4b`）`pkg/ai/agents`：`TestValidate_L3LockedParamsCarried` / `TestValidate_L3LockedParamsUnverifiable`（2 子用例：没声明、只声明一部分）/ `TestValidate_L3LockedParamsDriftNotRetried` / `TestValidate_L4LockedParamsCarried` / `TestValidate_L4LockedParamsUnverifiable` / `TestValidate_L4LockedParamsDriftNotRetried` / `TestValidate_L4LockedParamsUnsupportedRunnerFailsClosed`
  - 校验口径下推到 pipeline（2026-12-01，提交 `e334b1d`）`pkg/ai/pipeline`：`TestDiscoveryValidateFactors_L3CarriesRunLockedParams` / `TestDiscoveryValidateFactors_L4CarriesRunLockedParams` / `TestDiscoveryValidateFactors_UnverifiableIsNotPassed` / `TestDiscoveryValidateFactors_NoBacktestLegIsNotPassed` / `TestDiscoveryValidateFactors_DriftIsNotPassed` / `TestDiscoveryRun_RecordsLockedParamsInResult`
  - 破坏验证见 `reports/v2/E-V40-{1}/mutation.log`（工具腿三条：锁值不下发 / 跳过锁定声明检查 / drift 并进 invalid；校验腿四条：L3 不发锁 / 跳过缺声明闸门 / drift 降级成 warning / L4 走无锁入口；pipeline 腿三条：不可校验当通过 / 丢 run 级声明 / 产物不记口径）
  - core 侧同一 E-ID 的闸门验收在 `tellurion` 仓，不在本仓；本仓只登记 agent 腿，不合并声称 core 腿
