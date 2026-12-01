# 0004 · MCP 工具出网声明式：声明在工具侧、默认拒绝、拒绝必留痕

- **状态**：已裁决（2026-12-01，agent 侧交代单「MCP 工具网络访问声明式化」）
- **场景**：V-39 的 agent 侧已有 capability（工具 / 路径 / 数据域 / 限额）与调用审计，但**没有网络维度**：工具能连哪里，只由装配时传给它的客户端决定；调用方往 `url` 类入参里塞一个目标，也没有任何一层按工具声明拦截；被拒的请求没有任何记录。设计原文（`tellurion-docs:docs/design/v2-0-implementation-design.md` §V-39、高层 §V-39）对三件事都**没有写死**：出网声明长什么样、在哪一层校验、拒绝留痕落哪张表。本 ADR 按三条原则补齐：默认拒绝（不是默认放行后再加固）、声明显式写在工具侧（不存在「没声明就等于不限」）、每一次拒绝都留痕到能回答「谁 / 哪个工具 / 想访问什么 / 何时被拒」。
- **决策**：
  1. **声明形状** = `NetworkTarget{Protocol, Host, Port}`，由工具实现可选接口 `tools.NetworkDeclarer.DeclareNetwork()` 显式列出；精确匹配（协议 + 主机 + 生效端口），`Port=0` 表示该协议默认口（http 80 / https 443），不支持通配与网段；没实现接口与声明空集合都是「没有允许的目标」，运行期一律拒绝（拒绝种类分别记 `undeclared` / `out_of_scope`）。
     - 为什么选这个：工具自己知道客户端指向哪里，声明放在工具侧就无法被调用方改写；精确匹配让「多开一个口子」必须是一次显式代码改动，而不是一条配置写歪。
     - 另外两个为什么不要：**通配 / 网段**（`*.internal`、`10.0.0.0/8`）在默认拒绝下等于把授权单位放大到「一片地址」，一条 `*` 就把门整个打开，且审计里写不清「到底允许了哪个目标」；**把目标写进入参 schema 由调用方传**——那等于让被约束方自己填约束，和「声明在工具侧」直接冲突。
  2. **校验点** = 两层：`tools.Registry.Execute`（唯一执行入口）把工具声明绑进 context 作为**出网许可**，并对 `url|endpoint|base_url` 入参先做目标预检（SSRF 的静态一半，拒绝发生在副作用之前）；`tools.NetworkGuard`（`http.RoundTripper`）在每次真实连接前按许可再判一次（动态一半）。没有许可、未声明、声明外三种情况都是拒绝，没有放行兜底。
     - 为什么选这个：Registry 是 HTTP handler、MCP Server、loop 的共同入口，闸门放这里，「加一个工具」自动获得约束，不需要作者记得写；运行期再判一次，是因为静态入参拦不住「工具代码自己换了目标」。
     - 另外两个为什么不要：**只在 `mcp.Server.CallTool` 校验**——`POST /api/tools/:name` 与 loop 直调不经过它，等于只锁了一扇门；**只让工具在内部自检**——新增工具漏写就是静默放行，而且审计口径会随作者而变。
  3. **留痕表** = 复用 `ai.mcp_tool_calls`（V-39.P5 已定的唯一 MCP 审计面）：拒绝行 `outcome=denied`，`capability` 是「谁」、`tool` 是「哪个工具」、`called_at` 是「何时」、`error_text` 以固定文案写「想访问什么 + 当时的声明 + 拒绝时刻」。不加列、不新建表。
     - 为什么选这个：那张表本来就是「一次 MCP 调用尝试一行、成败都记」，拒绝是其中一种结果；加一张表会出现两个审计面，读「谁被拒了几次」要联合查询，且 capability/tool/时刻会双写漂移。
     - 另外两个为什么不要：**给 `ai.mcp_tool_calls` 加 `network_target` 列**——查询更结构化，但要动 DDL/迁移/`docs/db-schema.md` 三处，而当前表的口径明确是「只落摘要、不承担回放」，收益不抵迁移风险；**新建 `ai.mcp_network_denials`**——第二审计面，且同一事实两处记录必然漂移，留给「拒绝量级大到需要独立索引」时再评估。
- **判据**：
  - `go test ./pkg/ai/tools -run TestNetwork -count=1`：声明形状、精确匹配、坏声明不参与匹配、入参越界、未声明工具的许可为 `declared=false`。
  - `go test ./pkg/ai/mcp -run TestNetworkDeclaration -count=1`：经 `Server.CallTool` 端到端——声明外拒绝、未声明拒绝、命中放行、工具吞掉错误也留痕，且 denied 行四要素齐全。
  - 破坏验证（独立 worktree，逐条改坏必须红）：① 闸门把「没有许可」改成放行；② 目标匹配只比主机（忽略协议/端口）；③ Registry 不再绑定许可。
- **代价 / 后果**：
  - **只覆盖 HTTP(S)**：`NetworkTarget` 的协议字段就是 http/https，裸 TCP / UDP 不在模型内；工具若自建 `net.Dial` 需另立模型。
  - **一次运行期拒绝可能有两行审计**：闸门写一行 `denied`（保证「拒了必留痕」，即使工具把错误吞掉），`AuditGate.Call` 再记一行调用结果（错误传播出来时也是 `denied`）。两行语义不同（出网拒绝 vs 调用结果），不合并；统计「拒绝次数」时应按闸门行或按调用去重。
  - **非 MCP 调用面主体**：已收口（见「补充裁决 1」）：`POST /api/tools/:name` 不再有无主体的执行路径。
  - **工具侧 client 接线**：已收口（见「补充裁决 2」）：backtest / factor / expression / strategy / risk 与 data 三工具的工具侧实例全部挂闸门。
  - **只读 MCP Server 仍未在生产装配**：本 ADR 交付的是可装配、可判据的机制，不声称「生产已启用」。
## 补充裁决（2026-12-01，收口两半）

### 1. `POST /api/tools/:name` 的主体：补可靠身份，而不是关掉路由

- **决策**：该入口不再存在「没有主体也执行工具」的路径。`enforced` 形态下主体取自鉴权中间件解析出的 JWT claims（`http-tools:user=<username>#<id>`，无用户名时退 `http-tools:role=<role>`）；`open` 形态下主体是 `http-tools:open`——它不是某个人，但它是**进程启动时显式声明的匿名开放态**，不来自任何请求头，调用方改不了，因此是可靠（不可伪造）的事实；`authModeUnavailable` 在 `authorizeTool` 就 503，到不了执行；万一仍取不到主体，handler 直接 503 `TOOL_CALLER_UNAVAILABLE` 并说明「no auditable caller identity」，**不执行**。
- **为什么选「补身份」**：这条路由是 enforced 部署下合法的工具调用面（viewer/trader/admin 都能按副作用等级调用），关掉它等于用「功能消失」换「留痕完整」；而 open 形态本来就是本地/测试的显式声明，把它的主体记成 `open` 是诚实的——它说明这次调用没有具体的人，但说清了「是谁允许的」。
- **为什么不选另两条**：**关掉路由**会让 enforced 下的合法调用一起消失，且现有 RBAC/前端契约要跟着改；**限制成内部路径**需要引入进程内调用凭证（新机制），比用已有 claims 更重，而且 open 形态下仍然回到「没有主体」的老问题。
- **判据**：`TestToolCallerIdentity`（open / enforced 无 claims / enforced 有 claims 三态）、`TestToolCallerIdentity_NoIdentityRefused`（无身份 ⇒ 401，不执行）、`TestToolNetworkDenialIsAudited`（denied 行 `capability=http-tools:open`，工具零真实连接）。改坏即红：把无主体分支改成返回一个编造的主体（如 `http-tools:unknown`）、或 handler 不把主体绑进 ctx，前两组/审计断言立即失败。

### 2. `pkg/ai/client` 系列：在范围内，接上去

- **判定**：在范围内。这些 client 是工具真正取数/回测/校验的出口——`backtest.run`、`walk_forward_validate`、`factor.compute`、`validate_factor`、`strategy.list`、`get_market_regime` 都经它们发 HTTP。把它们排除在外，等于只护住了 data 旁路、没护住主路。
- **做法**：6 个面向工具的 client 增加 `WithTransport(http.RoundTripper)` 构造选项（`BacktestClient / FactorClient / ExpressionClient / StrategyClient / RiskClient / ReferenceDataClient`）；`cmd/ai/builders.go` 用同一份闸门装配工具侧实例；`BacktestClient.CloneWithTransport` 把「工具用」与「流水线/explore 用」分成两个实例——同一个 core 端点，两种调用面，按实例而不是按调用点切换。`WithTransport(nil)` 保持标准库默认（审计面不可用时的降级，与「整套 MCP 审计关闭」同态）。
- **工具侧声明同步补齐**：接上闸门后，工具若还「没有声明」就会被自己拒掉，因此同一批工具补了 `DeclareNetwork()`——`backtest.run` / `walk_forward_validate` / `factor.compute|evaluate|ic` / `factor.validate` / `strategy.list|get` / `get_market_regime`，声明取自各自依赖 client 的 `NetworkTargets()`；`HTTPBacktestRunner` 声明 **core + data 两条腿**（universe 别名解析会先打 data）。依赖报不出目标 ⇒ 空声明 ⇒ 运行期拒绝（fail-closed），不存在「没声明等于不限」。
- **范围边界（写清由谁管）**：本条只管**工具执行期间的出网**。不在范围内的：Copilot 资产登记（`asset_registrar.go` 的 `StrategyAssetClient`，非工具调用）、LLM 供应商调用、pipeline/explore 对 core 的调用——它们没有「哪个工具」这个坐标。**归属**：资产登记由资产服务自身的鉴权 + `StrategyAssetClient` 的服务凭证管；LLM 供应商调用由 LLM 客户端的 API key 与 `pkg/ai/budget` 的预算闸门管；pipeline/explore → core 由 core 侧鉴权（JWT / service token）与部署网络策略管。若要把「进程内所有出网」都声明化，需要另立模型（不属于 V-39）。
- **判据**：`TestWithTransport_AllToolFacingClients`（六个 client 都接受注入、不注入保持默认）、`TestTransportGuardDeniesUndeclared`（无许可拒绝 + 留痕 + 零连接）、`TestCloneWithTransport`（副本挂闸门、原实例不受影响）、`TestRunnerNetworkTargets`（回测工具声明 core + data 两条腿）、`TestToolDeclareNetwork_*`（工具声明取自 client 端点；端点解析不出主机 ⇒ 空声明即拒）。改坏即红：任一 client 构造器不应用 transport、`CloneWithTransport` 把闸门挂回原实例、或工具声明不再取自依赖，对应用例失败。

**替代关系**：不替代本仓既有 ADR；不改 V-39 的 kit/core 腿——`AGENT-V2-W5-MCP-SANDBOX-NETWORK-DECLARATION`（`I-V39.P4` / `E-V39-3`）仍 ⏸，本条不声称 `E-V39-3` 通过。
