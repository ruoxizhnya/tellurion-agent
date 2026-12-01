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
  - **非 MCP 调用面留痕不完整（显式缺口）**：`ai.mcp_tool_calls.capability` 是必填的主体坐标，而 `POST /api/tools/:name` 这类调用没有 capability。此时拒绝仍然发生（fail-closed），但 `RecordNetworkDenial` 返回 `ErrMCPAuditUnavailable`，错误里明说「这次没记下来」——不写一行 `capability="unknown"` 的假证据。补齐需要调用面提供主体标识，或把表拆出「无主体」通道，另立单。
  - **接线只到 data 三工具（显式缺口）**：`data.ohlcv / data.stocks / data.fundamentals` 的客户端已挂在闸门上；`pkg/ai/client` 系列（backtest / factor / strategy / expression / risk）各自 `new http.Client`，本轮未接线，它们今天属于「有声明接口、未接到闸门」。补齐要给这些 client 增加 transport 选项并在 builders 里分「工具用」与「流水线用」两个实例，另立单。
  - **只读 MCP Server 仍未在生产装配**：本 ADR 交付的是可装配、可判据的机制，不声称「生产已启用」。
- **替代关系**：不替代本仓既有 ADR；不改 V-39 的 kit/core 腿——`AGENT-V2-W5-MCP-SANDBOX-NETWORK-DECLARATION`（`I-V39.P4` / `E-V39-3`）仍 ⏸，本条不声称 `E-V39-3` 通过。
