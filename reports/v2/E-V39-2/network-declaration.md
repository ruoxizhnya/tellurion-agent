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
go test ./pkg/ai/client -run 'TestWithTransport|TestTransportGuard|TestCloneWithTransport' -count=1 -v
go test ./pkg/ai/tools/builtin -run 'TestNetworkTargetsOf|TestToolDeclareNetwork' -count=1 -v
go test ./cmd/ai -run 'TestRunnerNetworkTargets|TestToolCallerIdentity|TestToolNetworkDenialIsAudited' -count=1 -v
go test ./pkg/ai/... ./cmd/ai/... -count=1
go test ./... -count=1
```

> **2026-12-01 07:44 复跑说明**：本仓当时有**另一个并行会话**正在改 `initial_capital`（`pkg/ai/pipeline`、`pkg/ai/agents`、`pkg/ai/client` 的部分 `_test.go` 与其新增测试），其半成品把全量套件里的 `TestHTTPBacktestRunner_*` 打红；本条涉及的所有包/用例（上面前五条）全部绿。全量套件需在该并行改动落地后重跑，不走本条判据。

覆盖：声明形状与精确匹配（协议/主机/端口三项任一不同即拒）、坏声明不参与匹配、未实现接口 ≠ 不受限、入参目标越界/相对地址拒绝、Registry 执行前拒绝且工具零执行、无许可/未声明/声明外三类拒绝、命中放行、留痕四要素（capability / tool / 目标 / 时刻）、工具吞掉错误仍留痕、留痕失败不把拒绝变成放行。

## 3. 破坏验证（独立 worktree，HEAD=8662244〔M1–M3〕/ 72b67d9〔M4〕/ c5b47c8〔M5–M7〕/ 51d7947〔M8〕）

每条：改坏 → 复跑 → 复红退出码 → `git checkout -- .` 还原 → SHA256 与主工作树逐字节对照 → 复绿。

| 编号 | 改坏点 | 复红内容 | 退出码 | 还原 SHA256（与源一致） | 复绿 |
|---|---|---|---|---|---|
| M1 | `netguard.go`：没有许可时改成 `return g.base.RoundTrip(req)`（未声明即放行） | `TestNetworkGuard/没有许可一律拒绝`、`HTTPClient 走同一道闸门` | 1 | `3775C390…101270` | 0 |
| M2 | `netpolicy.go`：`Matches` 只比主机，忽略协议与端口（声明外访问放过去） | `TestNetworkGuard/声明外目标拒绝`、`TestNetworkDeclaration/目标按协议主机端口精确匹配`、`端口0等价于协议默认口` | 1 | `0A2BD936…52AB3E` | 0 |
| M3 | `registry.go`：`Execute` 不再绑定出网许可（声明形同虚设） | `TestNetworkDeclaration/Registry 为工具绑定声明许可`、`未声明工具拿到的是未声明许可`；mcp 侧三条 | 1 | `0A7DB16A…1B1A94` | 0 |
| M4 | `netguard.go`：`deny` 不再调用 `RecordNetworkDenial`（拒绝不留痕） | `TestNetworkGuard/没有许可一律拒绝`、`工具未声明时拒绝`、`声明外目标拒绝`、`拒绝留痕带调用主体`、`留痕失败不把拒绝变成放行`；mcp `工具吞掉出网错误也必须留痕` | 1 | `3775C390…101270` | 0 |
| M5 | `handlers_tools.go`：无主体时编造 `http-tools:unknown`（伪造身份） | `TestToolCallerIdentity/enforced 且没有 claims 时不伪造主体`、`TestToolCallerIdentity_NoIdentityRefused` | 1 | `91E07F88…D15CC3` | 0 |
| M6 | `handlers_tools.go`：执行时不绑 `WithNetworkCaller`（留痕缺主体） | `TestToolNetworkDenialIsAudited`（denied 行 0 条） | 1 | `91E07F88…D15CC3` | 0 |
| M7 | `factor_client.go`：构造器不应用 `WithTransport`（工具侧 client 不挂闸门） | `TestWithTransport_AllToolFacingClients`、`TestTransportGuardDeniesUndeclared` | 1 | `C4D3AFCB…CB7F5E` | 0 |
| M8 | `http_runner.go`：跳过别名解析直接打 core（删掉 data 腿） | `TestBacktestRunner_AliasResolutionHitsDataFirst`（第一步不是 data）、`TestBacktestRunner_DataFailureStopsBeforeCore` | 1 | `A814EE15…D03218` | 0 |

**事故与修复（同仓并行会话）**：`fb53f42` 在提交 `cmd/ai/http_runner.go` 时误带入了另一路未提交的 `initial_capital` 5 行，导致该 commit 单独构建失败（依赖未提交的 `client.InitialCapitalFromContext`）。`51d7947` 已回退这 5 行、保留本条自己的出网声明，并在独立 worktree 核过 `go build ./...` 与两条顺序用例；远端 main 现为 `51d7947`。本条此后不再改 `pkg/ai/pipeline`、`pkg/ai/agents` 与 client 测试文件。

M1/M4 分别对应交代单的两条反例：「未声明即放行」与「拒绝不留痕」；M2 对应「声明外的访问放过去」；M3 证明声明真的接在链路上（不绑许可 = 声明失效）。

## 4. 交付与接线

- 新增 `pkg/ai/tools/netpolicy.go`（声明/许可/入参预检/结构化拒绝）与 `netguard.go`（运行期闸门）。
- `Registry.Execute`：载荷检测 → schema 校验 → 出网入参预检 → 绑许可 → 执行。
- `mcp.Server.CallTool`：把 capability 绑进 context，运行期拒绝也能回答「谁」。
- `ai.AuditGate`：`RecordNetworkDenial` 落 `ai.mcp_tool_calls(outcome=denied)`；`Call` 把 `*tools.NetworkDenial` 映射为 `denied`。
- `cmd/ai/builders.go`：data 三工具 + factor / expression / strategy / risk 的工具侧 client 全部挂闸门（Agent 侧出网主路，不只是 data 旁路）；`cmd/ai/main.go` 用 `CloneWithTransport` 给回测/walk-forward 分出工具实例，流水线/explore 保持不带闸门的实例；`cmd/ai/main.go` 的非工具读取（成分股别名、交易日历）不挂闸门。
- 工具侧声明同步补齐：`backtest.run` / `walk_forward_validate` / `factor.compute|evaluate|ic` / `factor.validate` / `strategy.list|get` / `get_market_regime` 实现 `DeclareNetwork()`，取自依赖 client 的 `NetworkTargets()`；回测 runner 声明 core + data 两条腿（别名解析先打 data）。依赖报不出目标 ⇒ 空声明 ⇒ 拒绝。
- `cmd/ai/handlers_tools.go`：`POST /api/tools/:name` 执行前确定可审计主体（enforced→JWT claims、open→`http-tools:open`），取不到主体直接 503，不再有无主体执行路径。

## 5. 缺口收口（2026-12-01 第二轮）

| 原缺口 | 结论 | 判据 |
|---|---|---|
| HTTP 工具入口没有 capability | **已收口**：enforced 取 JWT claims（`http-tools:user=<name>#<id>`，退 `role=<role>`）；open 记部署声明的 `http-tools:open`；取不到主体 ⇒ 503 `TOOL_CALLER_UNAVAILABLE`，不执行 | `TestToolCallerIdentity*`、`TestToolNetworkDenialIsAudited`；M5/M6 |
| `pkg/ai/client` 系列未接闸门 | **已收口**：六个面向工具的 client 支持 `WithTransport`，builders 统一挂闸门；`BacktestClient` 分「工具用 / 流水线用」两实例 | `TestWithTransport_AllToolFacingClients`、`TestTransportGuardDeniesUndeclared`、`TestCloneWithTransport`；M7 |

仍在边界外（写明归谁管，不当作「非工具路径」豁免）：

1. **非工具出网**：Copilot 资产登记（`asset_registrar.go` 的 `StrategyAssetClient`）、LLM 供应商调用、pipeline/explore 对 core 的调用——它们没有「哪个工具」这个坐标，不属 V-39「MCP 工具出网」，归各自 client 凭证与部署网络策略；要把「进程内所有出网」都声明化需另立模型。
2. **只覆盖 HTTP(S)**：裸 TCP/UDP 不在 `NetworkTarget` 模型内。
3. **只读 MCP Server 仍未在生产装配**：本条交付机制与判据，不声称生产已启用。
4. **装配条件**：`netGuard` 只在 audit store 非 nil 时构造（审计面不可用即整套 MCP 审计关闭的降级态），此时 `WithTransport(nil)` 保持标准库默认。
