---
type: archive
status: archived
period: 2026-12
---

# TASKS 归档 — 2026-12（tellurion-agent）

> 收口任务原文、施工记录与验收输出。活跃层 `docs/TASKS.md` 只保留未完成项并以一行 `completed-YYYY-MM-DD:` 指向本文件。
> 检索索引：

| ID | 标题 | 收口日期 | commit | 证据 |
| --- | --- | --- | --- | --- |
| `AGENT-DATA-SERVICE-TOKEN` | `DataSourceClient` 读 data 的服务凭证 | 2026-12-01 | 见 `git log --grep AGENT-DATA-SERVICE-TOKEN` | [core 真鉴权栈验收](../../../tellurion/reports/realauth-2026-12-01/summary.md) |

---

## 2026-12-01 收口

### `AGENT-DATA-SERVICE-TOKEN` · `DataSourceClient` 读 data-service 的服务凭证 [P1] ✅ 2026-12-01

> 档 3（实现）· 来源：core `CORE-S1-UNATTENDED-AUTH-PATH` 的前置缺口（真鉴权栈冷启动实测 401）· 顺序 2-1 · 依赖：data-service 读面鉴权已上线

- **① 目标**：让 agent 的只读数据客户端在**真鉴权**（第 1 态）下也能读 data-service，使「无人干预」通路不断在「指数别名 → 成分股」「lookback 日历」这两步；同时保证未配 token 的开放态行为逐字节不变。
- **② 上下文**：`pkg/ai/tools/builtin/datafetch.go` 的 `DataSourceClient` 原先只有 `baseURL` + `*http.Client`，`doGet` 不带任何凭证；data-service 的三条读面（`GET /index/{code}/constituents`、`GET /api/v1/trading/calendar`、`GET /ohlcv/{symbol}`）在 `internal/httpapi/policy.go` 里登记为 `service|viewer|trader|admin` 必居其一，因此 data 配了 `JWT_SECRET` 后 agent 全是 401。agent 是无人干预调用方，没有入站用户 JWT 可转发，只能用自己的服务身份（`sub=service:agent`，`role=service`）。既有先例：`pkg/ai/client` 的 `WithServiceToken`（`AGENT-CORE-BACKTEST-SERVICE-TOKEN`）。
- **③ 要求**：① 客户端加凭证能力，构造函数保持向后兼容（可变选项，既有两参调用不破）；② 只在有值时发 `Authorization: Bearer`，空值/纯空白一律不发头；③ 配置键 `data_service.token` 落 `config/ai-service.yaml`（恒空占位），env 覆盖名 `DATA_SERVICE_TOKEN`；④ 两处构造点（`cmd/ai/main.go`、`cmd/ai/builders.go`）都注入；⑤ 空值时启动打一条 WARN 点名「真鉴权栈会 401」，不静默。
- **④ 约束与非目标**：不在本仓做「从入站请求转发 JWT」（无人干预场景本就没有入站 JWT）；不改 data-service 的档位（它是 policy 的所有者）；不做服务发现、不做 token 轮换/刷新；不把 token 写进仓库任何文件（含 `.env`）。
- **⑤ 验收**：① 单测两条：配了 token ⇒ 三条读面都带 `Bearer <token>`；空值与纯空白 ⇒ 不发 `Authorization`；② 破坏验证：注释掉设头那一行 ⇒ 用例如实报 `expected "Bearer svc-agent" actual ""`，逐字节还原后复绿；③ 真栈：`tellurion-realauth`（第 1 态）下 explore 3 轮无一条因 401 失败，`ai.experiments` 落 6 条 attempt（4 completed / 2 invalid / 0 环境失败）。
- **⑥ 边界**：凭证签发归 core（`tools/issue_service_token.go`）；身份拆分口径归 core（`service:core` vs `service:agent` 不共用一个值）；本仓只管「消费 `DATA_SERVICE_TOKEN` 并在只读面上带头」。

- **施工记录（2026-12-01，提交 `d7f271f`）**：
  - `pkg/ai/tools/builtin/datafetch.go`：`DataSourceClient` 增 `token` 字段与 `DataSourceOption` / `WithServiceToken`；构造函数改为 `NewDataSourceClient(baseURL, hc, opts ...DataSourceOption)`（两参调用零改动）；`doGet` 在 `c.token != ""` 时设头；删除注释里「与成分股读取同一条**匿名只读通道**」的过期口径，改为「配了 token 就带 Authorization；空 token 不发头，仅开放态可用」。
  - `cmd/ai/main.go`：读 `data_service.token`，经 `WithServiceToken` 注入给 `poolResolver` 与 `lookback` 日历读面共用的那个 `dataClient`；空值时 `logger.Warn()` 点名 `DATA_SERVICE_TOKEN`。
  - `cmd/ai/builders.go`：Group 3（Data fetch 工具）的 `dataClient` 同样注入。
  - `cmd/ai/lifecycle.go`：`v.BindEnv("data_service.token", "DATA_SERVICE_TOKEN")`。
  - `config/ai-service.yaml`：新增 `data_service.token: ""` 与 env 对照表一行；注释写明「入库文件恒为空，部署经 env 注入」。
  - `pkg/ai/tools/builtin/datafetch_test.go`：测试桩记录 `lastAuth`；新增 `TestDataSourceClient_SendsServiceToken`（成分股 / 日历 / OHLCV 三条读面都带头）与 `TestDataSourceClient_EmptyTokenSendsNoAuthorization`（空值、纯空白都不发头）。
  - 破坏验证：把 `if c.token != "" { req.Header.Set(...) }` 临时改成 `&& false` ⇒ `TestDataSourceClient_SendsServiceToken` 红（`expected "Bearer svc-agent" actual ""`）；还原后 `go build ./...`、`go vet ./cmd/ai ./pkg/ai/tools/builtin`、相关单测全绿。
  - 真栈证据：`tellurion-realauth`（独立 project/端口/卷/库，`JWT_SECRET` 在岗）3 轮 explore（csi300，2026-10-01..11-13，`max_tries=2`）→ 6 条 attempt：4 completed、2 invalid（`type="custom"` YAML 不支持、`zero_trades`）、**0 环境失败**；`ai.ai_costs` 8 calls / prompt 3,126 / completion 13,684 / $0.016303。明细见 core 仓 `reports/realauth-2026-12-01/summary.md`。
