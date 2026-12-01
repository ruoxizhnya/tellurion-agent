# V2.0 · V-29（I-V29.P3/P6）· 错误点名 owner 与修法 · 登记

- 会话/任务：`E-V29-2`（设计 §3「参数校验」；`I-V29.P3` fail-fast、`I-V29.P6` 可读错误）
- 登记日：2026-12-01
- 文件域：`pkg/ai/diag/**`、`pkg/ai/intent/{parser,encoding}.go`、`pkg/ai/tools/schema.go`、
  `pkg/ai/skill/{spec,host}.go`、`pkg/ai/client/backtest_rejected.go`、`pkg/ai/loop/{gate,committee}.go`、
  `reports/v2/E-V29-2/mutation.log`、本文件
- **范围说明（不合并声称）**：设计 §3 的 `E-V29-2` 行落点在 core `pkg/strategy`（`TestFailFast` /
  `TestReadableError` 仍不存在）。本仓交付的是**同一条要求的 agent 侧腿**：所有面向使用者的错误出口
  必须点名 owner、具体缺什么、怎么修。core 腿未建，故 `E-V29-2` **整体不声称通过**；本文件只登记
  agent 侧已完成的断言与破坏验证。

## [T] 单测证据

- `E-V29-2`（agent 侧，`I-V29.P3/P6`）— 面向使用者的错误必须答出「谁的问题 / 错在哪 / 怎么修」：
  - 统一类型 `pkg/ai/diag`：`Error`（`owner` + `op` + `subject` + `problem` + `remedy` + 可选分类哨兵），
    唯一构造入口 `New`/`WithCause` 在**构造期**拒绝缺要素或笼统文案（`参数错误`/`执行失败`/`error` 等
    精确匹配集合），字段不导出 ⇒ 不存在「先建出来再忘记校验」的路径；`Validate(err)` 供判据断言，
    裸 `fmt.Errorf` 与直接透传的上游错误一样判不合格。
  - `go test ./pkg/... -run TestErrorOwnership -v`（`pkg/ai/diag/ownership_test.go`，五个出口各一条，
    全部走生产入口真跑）：
    - 意图解析：`Parse(ctx, "")` ⇒ `owner=用户输入`，subject 点名 `description`；含 U+FFFD 的输入 ⇒
      同一 owner，修法点名「UTF-8」；
    - 工具入参：`tools.ValidateArgs` 缺必填字段 ⇒ `owner=用户输入`，subject 带 `"symbol"`，修法「补上字段」；
    - 技能声明：`SkillSpec.Validate` 缺 `Version` ⇒ `owner=策略定义`，subject 点名字段；
    - 回测拒绝：HTTP 400 `locked_params_drift` 真响应 ⇒ `owner=平台配置`，subject 点名 `locked_params`，
      problem 保留 core 原话（`commission_rate …`），且 `errors.Is(err, ErrLockedParamsDrift)` 不被吃掉；
    - 委员会拒绝：真 `loop.Controller.Run` + 固定「无法评估」结论 ⇒ `owner=策略定义`，problem 含
      「不予交付」，修法指向补证据；`out.Admission.State=rejected`（拒绝的是交付，Tries 仍返回）。
  - `go test ./pkg/ai/diag -run 'TestErrorValidateRejectsMissingElement|TestValidate' -v`：
    三要素缺任一（零值 / owner 非法 / 缺 op / 缺 subject / problem 为空或笼统 / remedy 为空或笼统）
    `Validate` 必拒；包装（`errors.Join` / `%w`）后仍可判定。
  - 破坏验证见 `reports/v2/E-V29-2/mutation.log`（两条：工具入参 / 回测拒绝的 problem 改回「参数错误」，
    均 EXIT=1，逐字节还原后复绿）。

## 边界与未覆盖（如实登记，不合并声称）

- **core 腿仍未建**：`TestFailFast` / `TestReadableError` 在 core `pkg/strategy` 不存在，`E-V29-2` 不得
  整体声称通过；本条只登记 agent 侧出口（意图解析 / 工具入参 / 技能声明 / 回测拒绝 / 委员会拒绝）。
- **未纳入本轮口径的出口**：`cmd/ai` 的 HTTP 层仍有个别 `httpserver.Fail(c, 400, "...")` 直接写文案
  （如 `direction is required`、`invalid attempt seq`）；它们是 handler 级字符串而非 error 值，
  改造需要连带改 `httpserver` 的响应形状，超出「错误出口统一三要素」的最小切片，留在后续单。
- **分类哨兵不变**：`errors.Is` 的分类线（`ErrInvalidArgs` / `ErrInvalidSpec` / `ErrLockedParamsDrift` /
  `ErrDebateGateClosed` / `ErrCommitteeNotWired` 等）全部保留，三要素经 `Unwrap` 与哨兵并存 ——
  改文案不等于改语义。
