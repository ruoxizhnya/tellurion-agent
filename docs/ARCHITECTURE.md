---
status: active
last-verified: 2026-11-30
verified-by: 2026-11-30 文档复核（新增 v2 目标指针 / 目标增量节与本次治理修复；仅文档复核，未重验代码现状）；此前：代码-文档对齐审计 —— 配置行号随 `config/ai-service.yaml` 重排校正（`:101`→`:72`）；DBT-18 状态按归档翻 ✅；三份契约（db / api / dataflow）边界未变
---

# 架构 — tellurion-agent

## 1. 定位

AI 实验员层：**实验循环 · 基因池 · 验证 · 工具编排 · Copilot**。

切分判据（DDD）：「怎么算」= core（仪器）；「试什么 / 怎么试 / 试完怎么判」= 本仓（实验员）。

## 2. 分层

```
HTTP 面（:8086）
  /api/explore · /api/copilot · /api/pipeline · /api/tools
        ↓
编排层
  loop（假设→尝试→评估） · gene_pool · pipeline · tools · causal
        ↓
执行（HTTP 粗粒度，QT-17 S3-c-3 起）
  core analysis-service :8085
    POST /api/backtest · POST /api/walkforward · POST /api/expression/validate
    GET  /api/expression/catalog · POST /api/risk/detect_regime
        ↓
数据
  ai.*（自持，QT-17）· run（结果）· market（数据）
```

> **本仓进程内不再有回测引擎 / 表达式 parser 与求值 / 行情 provider**（QT-17 S3-c-3/4）。
> 逐 bar 执行、DSL 解析与求值、取数全部留在 core 进程内；本仓一次请求覆盖整段区间，
> 凭证从入站请求转发。

## 2.1 候选生成的形状归属（DBT-18，2026-11-07）

**结论：选 (a)** —— 候选只在 agent 侧生成，并落本仓 `ai.factor_genes`；core 的
mining pipeline 随 `tellurion:SVC-CORE-AI-RETIRE` 退役。两边方向一致：core 不再写
`factor_genes` / `strategy_genes`，本仓成为这四张 AI 遗留表的唯一写者。

三选一的代价（写清才叫裁决）：

| 选项 | 做法 | 代价 |
|---|---|---|
| **(a) 采纳** | agent 生成候选 → `ai.factor_genes`；core mining 退役 | core 侧要删落库腿与 DDL（跨仓、串行在 `SVC-CORE-AI-RETIRE`）；本仓要自己承担生成质量与留痕 |
| (b) 否决 | core 保留 pipeline，新增候选投递 HTTP 端点 | 多一条跨仓契约 + 鉴权面（core 另单），agent 仍依赖 core 的落库语义；与「AI 数据归 agent」相悖 |
| (c) 否决 | 沿用 JSON 文件投递 | 文件不是数据归属，无法回答「这次候选是谁生成、用什么 seed」；本单会降级成只改生成算法 |

实现落点：

- **提议器**：`pkg/ai/search/mcts.go`（确定性 UCT 树搜索）+
  `pkg/ai/loop/mcts_proposer.go`（与 `TPEProposer` 同一个 `loop.Proposer` 接口）。
  端点 `POST /api/explore/runs` 用 `proposer=tpe|mcts` 切换，编排层不改。
- **候选生成 + 落库**：`pkg/ai/mining/generator.go` 复用基因池变异算子生成
  `aistore.FactorCandidate`；`pkg/aistore/factor_candidate.go` 用**单事务整批**写
  `ai.factor_genes`。生成失败时 `GenerateAndSave` 在落库前返回，不许出现半成品行。
- **确定性口径**：`seed` 是请求参数（`StartExploreRequest.Seed`）。不传时退回墙上
  时钟，但实际值会进启动响应、状态响应、日志，并写进每次尝试的 `Hypothesis`
  （随 `ai.experiments` 落库）。同 seed + 同观测序列必须给出同一串建议。
- **成本**：本单的 MCTS 与基因池变异都不调用模型，因此没有 LLM 成本；也没有绕过
  `pkg/ai/cost.go` —— 将来接入 LLM 提议器时，成本必须走同一份 `CostTable`。

## 3. 组件职责

| 包 | 职责 | 不做 |
|---|---|---|
| `pkg/ai/loop` | 实验循环：attempt、评估、择优 | 不实现回测 |
| `pkg/ai/gene_pool` | 因子/策略基因池 | 不做因子计算 |
| `pkg/ai/tools` | 工具注册与执行（`Registry` 是唯一执行入口：载荷检测 → schema 校验 → 执行） | 不做鉴权（用 kit） |
| `pkg/ai/mcp` | MCP 服务面：只读 Server、capability（工具/路径/数据域/限额）与拒绝语义；传输层未选型，暂不监听 | 不做协议帧、不做写能力（写 Server 未启用）；不做审计落库（走 `pkg/ai.AuditGate` + `pkg/aistore`） |
| `pkg/ai/skill` | 原子 Skill 契约层：`SkillSpec`（锁定参数 / 可变输入白名单 / 产物 schema / 版本）与 `SkillRun`，宿主 `Host` 只经 `tools.Registry` 执行，落 `ai.skill_runs` 审计 | 不承载计算（计算在工具里）；不定义跨仓 wire（contracts 无 `SkillSpec`，core `locked_params` 与 analytics `SkillReport` 挂起）；不做队列宿主（orch） |
| `pkg/ai/causal` | 因果判定 | 不改结果 |
| `pkg/copilot` | 自然语言 → 代码 → **静态沙箱门 + 编译**（⚠️ **终点不是回测**：`copilot.go:119` 明写「deliberately does not run a backtest with the generated code」，`:188` 的 `StrategyName` / `BacktestResult` 结构上恒不可填——未过 promote 人工闸门的产物不进回测，`BlockedPromoteGate`）| ~~不做沙箱（用 core）~~ → **沙箱在本仓进程内**：`CodeChecker`（正则静态门）+ `buildExecutor`（进程隔离 runner），实现取自 kit（`cmd/ai/builders.go` 引 `tellurion-kit/sandbox/*`；S7-P1-2 起本仓 `internal/sandbox` 已删，实测 `internal/` 只剩 `conformance` / `repoguard`）。⚠️ 今天 `config/ai-service.yaml:72` 的 `copilot.working_dir: ""` ⇒ **构建期恒 fail-closed**（`status="sandbox_rejected"`），部署上没人配 working_dir 就没有一次编译能过 |
| `pkg/aistore` | `ai.*` 的 DDL、迁移与（QT-17 ② 起）实验域读写 | 不碰仪器域表；不持有连接池（池归装配层） |
| `cmd/ai` | HTTP 面与装配 | 不含业务逻辑 |

## 4. 三份契约（功能的边界就在这三份文件里）

| 维度 | 文件 | 回答什么问题 |
|---|---|---|
| 数据形状 | [`db-schema.md`](db-schema.md) | 本仓拥有哪些表？谁能写？ |
| 接口形状 | [`api-schema.md`](api-schema.md) | 对外暴露什么？错误码与幂等怎么做？ |
| 流向与顺序 | [`dataflow.md`](dataflow.md) | 数据怎么流？哪里 fail-closed？ |

## 5. 依赖方向

```
contracts + kit
      ↑
tellurion-agent
      └──(运行期 HTTP)──► core analysis-service 的粗粒度端点
```

> QT-17 S3-d（2026-10-25）起编译期对 core **零依赖**（`go.mod` 无 require / replace）。

## 6. 关键决策

- [`adr/0001-编译期依赖-core-是过渡态.md`](adr/0001-编译期依赖-core-是过渡态.md)（S3-d 已收口：过渡态结束）
- [`adr/0003-候选生成归本仓-core-mining-退役.md`](adr/0003-候选生成归本仓-core-mining-退役.md)（DBT-18：候选生成归 agent，MCTS 提议器，落 `ai.factor_genes`）

## 7. 非目标（明确不做）

- 不做引擎、不做数据抓取、~~不做执行沙箱~~ → **不执行生成的代码**（ADR-024：LLM 产物只编译校验、不加载不运行）。本仓**有**编译期的沙箱门（正则静态检查 + 进程隔离 runner，实现取自 kit），与「不执行生成码」不冲突——判据见 §3 的 `pkg/copilot` 行
- 不做前端（在 ui）
- 不做策略资产版本管理（在 strategy）
- 不做实盘下单（在 core + broker）

## 8. 分期与状态

| 阶段 | 内容 | 状态 |
|---|---|---|
| QT-17 | `ai.*` 自持 + 双写对拍 + 停写 | ✅ **完成（2026-10-25，①~⑤ + ④ 停写复核；本仓台账 `docs/TASKS.md:192`）**：① DDL + 迁移机制已落 `pkg/aistore`（2026-10-23）；② 自有 store / 双写 / 切读已落（2026-10-23）；**④ 停写已落（2026-10-24，ODR-001）**：写路径只剩 `ai.experiments`，旧表冻结；~~③ 仪器域只读 port 等 D24 第 7 类动作~~ → **③ 已落（2026-10-25）**；**2026-11-11 订正**：core `QT-67` 两条端点已随 `SVC-CORE-DATA-RETIRE` 退役，交易日历改指 tellurion-data `GET /api/v1/trading/calendar`，上市窗口无服务提供（见 data 仓 `TASKS.md` ⏸） |
| S3 | 删 `replace ../tellurion`，改 HTTP | ✅ 2026-10-25：S3-a/b/c-1~4/d 全部落；`go.mod` 无 core require / replace，CI 单仓 checkout，`grep '"tellurion/'` 零命中 |
| DBT-18 | 候选生成归 agent + 确定性 MCTS 提议器 | ✅ 2026-11-07：归属 (a) 已落（§2.1 + ADR-0003）；MCTS / 落库 / seed 留痕已落；`-race` 腿 2026-11-10 经 Docker + CGO 实跑通过（归档 `docs/archive/tasks-archive-2026-11.md#DBT-18`） |
| — | SSE 已上线（OPS-01-A ✅ 2026-10-15） | ✅ |

## 9. v2.0 目标增量（目标，非现状）

> 本节只记**本仓在 v2.0 中会多做什么**，是目标而非现状；现行行为以上文与三份契约为准。v2.0 的唯一目标真相在 `tellurion-docs:docs/design/v2-0-target-architecture.md`，本仓不复制其正文；施工只认 `tellurion:docs/TASKS.md` 的工单，所需 ADR 未 `Accepted` 前不得当成已批准，未触发不建设。（2026-11-30 首增；2026-12-01 下推补齐「位置 / 契约边界 / 依赖方向 / 验收指向」四要素）

- **位置（v2 目标）**：控制面的 AI 实验员——「试什么 / 怎么试 / 试完怎么判」在本仓，「怎么算」仍在 core。v2.0 里本仓承担 5 组 `V-`（V-02 / V-19 / V-39 / V-40 / V-41）的 16 个 `I-` 点，全部落在控制面：工具与 MCP 边界、技能契约与审计、多 Agent 制衡；本仓不进执行面，也不持有生产写权。
- **本仓增量**：维持 Hermes 单一编排，复用 5+1 验证并完整计数；按痛点接入可选 Python 粗筛（只读研究快照、无生产写权、只有淘汰权；边界见已生效的 `ADR-042`，启用条件见其 D11 触发度量），按门禁评估旁路 challenger。
- **对外契约边界**：本仓对外只有两条腿——① 对接 core 的粗粒度 HTTP（形状以 core `openapi.yaml` 为准，本仓不复制）；② 与 `contracts` / `kit` 的编译期形状。v2 目标**不新增**第三条：不镜像 core 的业务表，不自造跨仓 DTO。`pkg/ai/tools/sideeffect.go` 的副作用分类仍是唯一准入点，模型输出不构成准入。
- **依赖方向**：上游 `contracts` + `kit`（编译期，`go.mod` 无 core 的 require / replace）；运行期经 HTTP 调 core 粗粒度端点。v2 不改变这个方向——Python 粗筛若启用，是**只读研究快照**的侧车，不回写、不取得生产写权。
- **验收判据指向**：5 组 `V-` / 16 个 `I-` 点 / 11 条 `E-`，逐条见 §9.1。他仓落点的不在本列（例：`E-V39-3` 的沙箱能力声明在 kit/core，`E-V29-2` 的 core 腿在 core）。
- **门禁关联**：P1b（5+1 完整计数、未评估 ≠ 通过）、P1d、P2b。
- **不变边界**：不在进程内跑引擎、不直连 core 业务表、不逐 bar 远程；AI 不直接下单或绕过确定性执行链。

### 9.1 本仓承担的 `V-` 与验收判据指向（指针，2026-12-01 下推）

> 只列 **ID 与落点**，不复述判据正文：判据原文 / 失败条件 / 命令以 `tellurion-docs:docs/design/v2-0-implementation-design.md` §3 为准，落地状态以 `tellurion-docs:docs/design/v2-0-landing-rate.md` 为准。`E-` 取自该点 `验收` 列与 §3 矩阵 `绑定 I-` 列的并集。

| V | 本仓 `I-` 点 | 验收 `E-` |
|---|---|---|
| V-02 | I-V02.P6 | E-V02-1 |
| V-19 | I-V19.P5 | E-V19-1 |
| V-39 | I-V39.P1、P2、P3、P5、P6 | E-V39-1、E-V39-2、E-V39-4 |
| V-40 | I-V40.P1、P5、P6 | E-V40-2、E-V40-4 |
| V-41 | I-V41.P1 ~ P6 | E-V41-1、E-V41-2、E-V41-3 |
