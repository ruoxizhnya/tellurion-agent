# V2.0 · V-40.P2 回测参数锁 · agent 腿登记

- 会话/任务：`AGENT-V2-W5-SKILL-LOCKED-PARAMS`（设计 `I-V40.P2`；core 腿由 `tellurion` 仓同日落地）+ `AGENT-V2-W5-VALIDATE-LOCKED-PARAMS`（同一 E-ID 的校验腿：L3/L4 公式校验发起的回测）+ `AGENT-V2-V40-EXPLORE-LOCKED-PARAMS`（候选 A：锁的声明面进策略产物，探索链路补齐锁）
- 登记日：2026-12-01
- 文件域：`pkg/ai/client/backtest_rejected.go`、`pkg/ai/client/backtest_client.go`、
  `pkg/ai/tools/lock.go`、`pkg/ai/tools/builtin/{backtest,locked_params}.go`、
  `pkg/ai/skill/host.go`、`pkg/ai/agents/{validate,validate_l4,validate_lock}.go`、
  `pkg/ai/pipeline/discovery.go`、`cmd/ai/http_runner.go`、
  `pkg/ai/yaml/{lock,config,generator}.go`、`pkg/ai/pipeline/{pipeline,lock_binding_store_test,lock_declaration_test}.go`、
  `pkg/aistore/{lock_bindings,schema}.go`、
  `reports/v2/E-V40-{1}/mutation.log`、`reports/v2/E-V40-1/real-stack.log`、
  `reports/v2/E-V40-1/real-stack-lock-bindings.log`、本文件

## [T] 单测证据

- `E-V40-1`（**agent 腿**）— 回测参数锁：
  - `pkg/ai/tools/builtin`：`TestBacktestTool_LockedParamKeys` / `TestBacktestTool_RejectsWithoutLockedParams`（4 子用例）/ `TestBacktestTool_RejectsRunnerWithoutLockSupport` / `TestBacktestSkill_LockedParamsFlow` / `TestBacktestSkill_UnlockedSpecIsRefusedBeforeRequest`
  - `pkg/ai/client`：`TestRunBacktest_LockedParamsRejections`（3 子用例）/ `TestRunBacktest_SendsLockedParams` / `TestRunBacktest_UnknownRejectionCode` / `TestRunBacktest_ServerErrorIsRetryable`
  - 校验腿（2026-12-01，提交 `a2b2e4b`）`pkg/ai/agents`：`TestValidate_L3LockedParamsCarried` / `TestValidate_L3LockedParamsUnverifiable`（2 子用例：没声明、只声明一部分）/ `TestValidate_L3LockedParamsDriftNotRetried` / `TestValidate_L4LockedParamsCarried` / `TestValidate_L4LockedParamsUnverifiable` / `TestValidate_L4LockedParamsDriftNotRetried` / `TestValidate_L4LockedParamsUnsupportedRunnerFailsClosed`
  - 校验口径下推到 pipeline（2026-12-01，提交 `e334b1d`）`pkg/ai/pipeline`：`TestDiscoveryValidateFactors_L3CarriesRunLockedParams` / `TestDiscoveryValidateFactors_L4CarriesRunLockedParams` / `TestDiscoveryValidateFactors_UnverifiableIsNotPassed` / `TestDiscoveryValidateFactors_NoBacktestLegIsNotPassed` / `TestDiscoveryValidateFactors_DriftIsNotPassed` / `TestDiscoveryRun_RecordsLockedParamsInResult`
  - 声明面（2026-12-01，提交 `c2f9ca7`，候选 A）`pkg/ai/yaml`：`TestDeriveLock_RequiresExplicitFillTiming` / `TestDeriveLock_RequiresExplicitRates` / `TestDeriveLock_RejectsUnknownFillTiming` / `TestDeriveLock_FingerprintChainsStrategyVersionAndValues` / `TestDeriveLock_RejectsCodeConstructedConfig` / `TestLockDeclaration_VerifyRejectsTamperedFingerprint` / `TestGenerator_WritesFillTimingDeclaration`；`pkg/ai/pipeline`：`TestPipeline_BacktestCarriesYAMLLock` / `TestPipeline_MissingFillTimingBlocksBeforeRequest` / `TestPipeline_LockDriftRejectedAtCreation` / `TestPipeline_LockDriftAllowsNewStrategyVersion`；`cmd/ai`：`TestHTTPBacktestRunner_CarriesDeclaredLockedParams` / `TestHTTPBacktestRunner_NoLockWithoutDeclaration`
  - 持久化绑定（2026-12-01，提交 `847171a`）`pkg/aistore`：`TestLockBindings_ConflictAndAppendOnly` / `TestLockBindings_UnreadableIsError`（需 `TEST_DATABASE_DSN`）；`pkg/ai/pipeline`：`TestPipeline_LockStoreConflictRejectsBeforeDispatch` / `TestPipeline_LockStoreUnavailableFailsClosed` / `TestPipeline_LockStoreRecordsDerivedBinding`
  - 破坏验证见 `reports/v2/E-V40-{1}/mutation.log`（工具腿三条：锁值不下发 / 跳过锁定声明检查 / drift 并进 invalid；校验腿四条：L3 不发锁 / 跳过缺声明闸门 / drift 降级成 warning / L4 走无锁入口；pipeline 腿三条：不可校验当通过 / 丢 run 级声明 / 产物不记口径；声明面腿四条：缺键补默认 / 指纹不覆盖锁值 / 去掉 drift 闸门 / 适配器丢 ctx 锁；持久化腿三条：冲突改成覆盖写 / 读不到当无冲突 / 执行前拒改成事后记日志）
  - 真栈（声明面）：镜像按 agent `c2f9ca7` 构建，run `7ec1764e` exp 15 `completed`，`params.locked_params` / `lock_fingerprint` / `strategy_version` 落库；对照 exp 14 为 `params_unlocked`，见 `reports/v2/E-V40-1/real-stack.log`
  - 真栈（持久化绑定，镜像按 agent `847171a`）：exp 16 completed 并绑定 `18d06bc1→deea2461`；exp 17/18 只改 YAML 锁值即在创建期被 drift 拒，台账指纹未变，core `run.backtest_results` 14→14（零执行），见 `reports/v2/E-V40-1/real-stack-lock-bindings.log`
  - core 侧同一 E-ID 的闸门验收在 `tellurion` 仓，不在本仓；本仓只登记 agent 腿，不合并声称 core 腿
