# CONTRACTS-REQ-01 · 参与 wire 的结构体必须带显式 json tag，并有守卫挡住「无 tag 结构体被序列化」

> 提出方：`tellurion-agent` · 日期：2026-12-01 · 状态：待落实（提出方不动 `tellurion-contracts` 仓）
> 关联：台账缺陷 `AGENT-DEFECT-WIRE-JSON-TAG`（`tellurion-agent:docs/TASKS.md`）；本仓修复提交 `2bdfd81`

## 1. 触发事实

升 `tellurion-contracts v0.11.0 → v0.14.0` 时发现：`domain.WalkForwardParams` 在 v0.12.0 及以前没有 json tag。

- 消费方（agent）直接序列化契约类型 → wire 键是 Go 字段名 `TrainDays` / `TestDays` / `StepDays`。
- 对端（core）用 snake_case 的解码 DTO（`train_days` / `test_days` / `step_days`）接收，未知键被 JSON 解码静默忽略，四个字段全部落零。
- 结果：core 回落默认窗口 250/60/60。**近一年「自定义 walk-forward 窗口」的调用全部没有生效**，且没有任何报错、日志或非零退出可供发现。
- 更糟的是消费方的测试把 `TrainDays` 钉成「正确形状」，把坏行为固化成断言；v0.13.0 补 tag 后测试变红，才暴露出来。

这是跨仓的通用失效方式：**字段静默消失，对端按默认值跑，代码看起来发了**。

## 2. 要求（最小集）

- **R1 显式 tag**：凡是会进入 wire 的结构体（请求 / 响应 / 事件 / 嵌套子结构 / 数组元素）的**每个导出字段**都必须带显式 json tag；不参与 wire 的导出字段必须写 `json:"-"`，不允许「靠缺省」。
  - 范围至少覆盖：`domain`、`engine`、`dto` 中出现在 HTTP 请求体/响应体里的类型，以及它们**传递闭包**内的嵌套类型（本条缺陷正是嵌在 `BacktestRequest.WalkForwardParams` 里的子结构）。
  - `omitempty` 等选项不强制统一，但 tag 键名必须显式。
- **R2 守卫**：提供一条可在 CI 跑的守卫，能挡住「无 tag 结构体被序列化」。
  - 建议形态：反射遍历 wire 类型集合（显式根类型 + 传递闭包），任何导出字段 `json` tag 为空或等于 `-` 以外的缺省即失败；失败信息必须给出**完整字段路径**（`BacktestRequest.WalkForwardParams.TrainDays` 这一级）。
  - 守卫必须覆盖嵌套与切片/映射元素；只扫根类型不算。
  - 守卫的根类型清单本身要可审计（新增 wire 类型必须登记），避免「新增结构体默认不受检」。

## 3. 反判据（验收会照着打）

**反判据：还能写出一个字段其实发不出去、但代码看起来发了。**

具体地，以下任一改动必须让守卫变红：

1. 在任一 wire 结构体上加一个无 tag 的导出字段（例如 `Foo int`）——哪怕没人用它；
2. 在 wire 结构体里嵌入一个无 tag 的嵌套结构体，且其字段都不带 tag；
3. 把某个字段的 tag 改写成与对端不一致的名字（`json:"TrainDays"`）而测试仍然绿。

守卫若只能覆盖根类型、或只检查「非空 tag」不检查嵌套，本反判据仍成立 ⇒ 视为未达标。

## 4. 验收与破坏验证

- 判据：`go test ./... -run TestWireStructsHaveJSONTags -v` 命中真实用例（不是零匹配绿），失败信息点名字段路径。
- 破坏验证（在 contracts 仓做）：加一个无 tag 的 wire 字段 ⇒ 守卫红且退出非零；逐字节还原 ⇒ 绿。
- 发布：单独发版本（建议 patch/minor 均可），并允许消费方按 pin 升级。

## 5. 边界

- **不改 wire 现值**：v0.14.0 已发布，本单只加规范与守卫；如需改字段名，另发版本并同步所有消费方。
- 白名单只允许「明确不进 wire」的类型，且要写明理由；不允许以「历史遗留」为由给结构体整块豁免。
- 本单不要求消费方复制镜像 DTO——那只是把漂移从类型层挪到两份手写代码之间。
