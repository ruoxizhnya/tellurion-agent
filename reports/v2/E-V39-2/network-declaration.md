# MCP 工具出网声明式（agent 侧腿）

- 日期：2026-12-01
- 提交：`8662244`（代码 + ADR）
- 口径：`docs/adr/0004-mcp-tool-egress-declaration.md`
- 关联：V-39（`I-V39.P3/P6`）agent 侧；**不声称** `E-V39-3`（沙箱 `network=unsupported` 在 kit/core，条目仍 ⏸）

## 1. 设计缺口（先报后做）

设计原文对三件事没有写死，本条按交代单给的三条原则自行裁定，取舍逐条记在 ADR-0004：

| 问题 | 设计原文 | 本条裁定 |
|---|---|---|
| 声明长什么样 | 高层 §V-39.P3 只写 capability =「工具 × 动作 × 环境的最小授权，默认拒绝」；P4 只写沙箱 `SandboxCapability.network=unsupported`；实现设计 `I-V39.P3` 落点写「工具/路径/数据域/限额」——**没有出网目标的类型/字段** | `tools.NetworkTarget{Protocol, Host, Port}` + 可选接口 `NetworkDeclarer.DeclareNetwork()`；精确匹配、`Port=0` 走协议默认口、无通配 |
| 在哪儿校验 | 实现设计把 SSRF 用例放 `internal/conformance`，未定执行期校验点 | `tools.Registry.Execute` 绑出网许可 + `url/endpoint/base_url` 入参预检；`tools.NetworkGuard`（`http.RoundTripper`）在每次真实连接前再判一次 |
| 留痕落哪张表 | 高层 §V-39.P5 只写「主体、参数摘要、结果、耗时」；`ai.mcp_tool_calls` 无目标列 | 复用 `ai.mcp_tool_calls`：`outcome=denied`，`error_text` 固定写「目标 + 声明 + 拒绝时刻」；不加列、不建表 |

**归属冲突（未解决，登记在此）**：`AGENT-V2-W5-MCP-SANDBOX-NETWORK-DECLARATION`（`docs/TASKS.md`）是 kit/core 的沙箱 runner 能力声明，与本条「MCP 工具声明出网目标」不是同一件事；本条不重开该条目，也不声称其证据项。

## 2. 判据（命中真实用例）

```
go test ./pkg/ai/tools -run TestNetwork -count=1
go test ./pkg/ai/mcp -run TestNetworkDeclaration -count=1
go test ./pkg/ai/tools/builtin -run 'TestDataToolsNetworkDeclaration|TestDataSourceClientUnparseableBaseURLDeclaresNothing' -v
go test ./pkg/ai/... ./cmd/ai/... -count=1
go test ./... -count=1
```

覆盖：声明形状与精确匹配（协议/主机/端口三项任一不同即拒）、坏声明不参与匹配、未实现接口 ≠ 不受限、入参目标越界/相对地址拒绝、Registry 执行前拒绝且工具零执行、无许可/未声明/声明外三类拒绝、命中放行、留痕四要素（capability / tool / 目标 / 时刻）、工具吞掉错误仍留痕、留痕失败不把拒绝变成放行。

## 3. 破坏验证（独立 worktree，HEAD=8662244〔M1–M3〕/ 72b67d9〔M4〕）

每条：改坏 → 复跑 → 复红退出码 → `git checkout -- .` 还原 → SHA256 与主工作树逐字节对照 → 复绿。

| 编号 | 改坏点 | 复红内容 | 退出码 | 还原 SHA256（与源一致） | 复绿 |
|---|---|---|---|---|---|
| M1 | `netguard.go`：没有许可时改成 `return g.base.RoundTrip(req)`（未声明即放行） | `TestNetworkGuard/没有许可一律拒绝`、`HTTPClient 走同一道闸门` | 1 | `3775C390…101270` | 0 |
| M2 | `netpolicy.go`：`Matches` 只比主机，忽略协议与端口（声明外访问放过去） | `TestNetworkGuard/声明外目标拒绝`、`TestNetworkDeclaration/目标按协议主机端口精确匹配`、`端口0等价于协议默认口` | 1 | `0A2BD936…52AB3E` | 0 |
| M3 | `registry.go`：`Execute` 不再绑定出网许可（声明形同虚设） | `TestNetworkDeclaration/Registry 为工具绑定声明许可`、`未声明工具拿到的是未声明许可`；mcp 侧三条 | 1 | `0A7DB16A…1B1A94` | 0 |
| M4 | `netguard.go`：`deny` 不再调用 `RecordNetworkDenial`（拒绝不留痕） | `TestNetworkGuard/没有许可一律拒绝`、`工具未声明时拒绝`、`声明外目标拒绝`、`拒绝留痕带调用主体`、`留痕失败不把拒绝变成放行`；mcp `工具吞掉出网错误也必须留痕` | 1 | `3775C390…101270` | 0 |

M1/M4 分别对应交代单的两条反例：「未声明即放行」与「拒绝不留痕」；M2 对应「声明外的访问放过去」；M3 证明声明真的接在链路上（不绑许可 = 声明失效）。

## 4. 交付与接线

- 新增 `pkg/ai/tools/netpolicy.go`（声明/许可/入参预检/结构化拒绝）与 `netguard.go`（运行期闸门）。
- `Registry.Execute`：载荷检测 → schema 校验 → 出网入参预检 → 绑许可 → 执行。
- `mcp.Server.CallTool`：把 capability 绑进 context，运行期拒绝也能回答「谁」。
- `ai.AuditGate`：`RecordNetworkDenial` 落 `ai.mcp_tool_calls(outcome=denied)`；`Call` 把 `*tools.NetworkDenial` 映射为 `denied`。
- `cmd/ai/builders.go`：data 三工具的 client 挂闸门（声明来自构造期 baseURL）；`cmd/ai/main.go` 的非工具读取（成分股别名、交易日历）不挂闸门。

## 5. 显式缺口（未做到的那一半）

1. **`pkg/ai/client` 系列未接线**：backtest / factor / strategy / expression / risk 各自 `new http.Client`，本轮只把 data 三工具接到闸门。这些工具今天「声明接口可用、闸门未接」。补齐要给 client 加 transport 选项并在 builders 分出「工具用 / 流水线用」两个实例，另立单。
2. **非 MCP 调用面留痕不完整**：`POST /api/tools/:name` 没有 capability，运行期拒绝仍发生（fail-closed），但 `RecordNetworkDenial` 返回 `ErrMCPAuditUnavailable`（错误里明说没记下来），**不写 `capability="unknown"` 的假证据**。补齐需要调用面主体标识，或给表加「无主体」通道。
3. **只覆盖 HTTP(S)**：裸 TCP/UDP 不在 `NetworkTarget` 模型内。
4. **只读 MCP Server 仍未在生产装配**（现状），本条交付机制与判据，不声称生产已启用。
5. **装配侧条件**：`cmd/ai/builders.go` 只在 audit store 非 nil 时给 data 工具挂闸门；store 为 nil 属于「整套 MCP 审计关闭」的降级装配（`NewAuditGate` 也构造不出来），此时不单独声称出网受限。
