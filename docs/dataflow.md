---
status: active
last-verified: 2026-12-07
verified-by: 2026-12-07 M0 补做 —— 探索一轮补「出网带 initial_capital / locked_params」与「读回已落库研究坐标」两段；此前：QT-32-A —— copilot 那条链路终点改到「沙箱编译 + promote 闸门」，生成链逐段落 ai.generation_chain
---

# Dataflow — tellurion-agent

> 目的：把「数据从哪来、在谁手里变形、到哪去」写死。**任何跨仓数据交换都必须能在本图上找到一条边**；找不到 = 这段代码在偷偷建第二条路。

## 1. 主链路

```
ui ──(HTTP/SSE)──► tellurion-agent (ai-service :8086)
                        │  ① explore loop：生成假设 → 组策略 → 跑回测
                        │  ② copilot：自然语言 → 代码 → 沙箱编译 → 【闸门】
                        │  ③ pipeline / tools：编排与工具执行
                        ↓
              core analysis-service（HTTP 粗粒度：回测 / walk-forward /
              表达式校验与目录 / 行情只读 / regime）—— 凭证从入站请求转发
                        ↓
              ai.*（本仓自持）/ run（结果）/ market（数据）
```

> **QT-32-A（2026-10-25）改了 ② 这条路的终点**：copilot 到「沙箱编译」为止，**不再**把 AI 产物送去回测。
> 判据是「有没有可核验的产物坐标」：产物要先登记进资产服务、由人 promote，才可能成为可执行资产
> （闸门真相在 `tellurion-strategy:internal/asset/ddl.go` 的 `strategy_artifacts.status`）。
> 旧实现在这里做的事是：`plugin.Open` 打开一个非 plugin 产物必然失败 → 回落成硬编码字面量
> `"generated-strategy"` → 拿它去 core 跑回测。core 从未注册过那个名字，所以这条路从来没通过，
> 只是断点在远端、本仓既没说谎也没留痕。
>
> **QT-32-B（2026-11-10）补上了那个坐标**：编译通过后本仓调 `tellurion-strategy` 的
> `POST /api/strategies` → `PUT /api/strategies/{id}/source`（→ `POST .../build` + 轮询，仅
> wasm/so 等产物载体），拿回**服务端签发**的 `strategy_id` / `version_hash`（产物载体再加
> `artifact_hash`），与生成链同一笔落库。载体默认 `carrier="dsl"`（第三轮裁决 ⑩），dsl 不产
> 字节码 ⇒ 不调 build、`artifact_hash` 为空。**闸门没变**：登记 ≠ 放行，promote 仍是人的闸门，
> 本仓不调 promote、不存结论、不跑回测。

### 生成链（QT-32-A / QT-32-B）

一次 copilot 生成的每一段推进都写 `ai.generation_chain`，一行 = 一次编译尝试：

```
POST /api/copilot/generate
  → 链第 1 行（prompt + 回测区间，build_state=none）   ← 写不进去就到此为止，连 LLM 都不调
  → LLM 出码 → staticcheck 闸（拒 → 源码+指纹留下，停在这行）
  → 每次尝试一行：source + source_sha256 → 先写「要编」，再跑沙箱 go build → 覆盖成 failed / passed
  → 编译通过 → 登记资产服务：strategy_id / asset_carrier / version_hash（+产物载体的 artifact_hash）
       ↳ 登记失败 = fail-closed（终态 sandbox_rejected，blocked_reason 留空，build_error 点名）
  → promote 闸门拦下：blocked_reason=promote_gate，job 终态 sandbox_rejected
```

`source_sha256` 覆盖的是**同一行 `source`** 的字节，不是 `version_hash` 也不是 `artifact_hash`；
后两者是资产服务签发的原值（QT-32-B），本仓只照抄、不自己算。链的最后一环 —— core 的 run 身份 ——
今天仍接不上，`BacktestResponse.ID` 已在客户端解出（`pkg/ai/client/backtest_client.go:285`），
丢在 `cmd/ai/http_runner.go:163`；把它送过 `contracts.BacktestRunner` 那一层是跨仓契约变更
（`docs/TASKS.md` QT-32-A ⑦-2）。

> **QT-17 S3-c-3 起**：本仓进程内没有引擎。pipeline 把 YAML 的表达式段映射成
> core 内置 `expression_template` 的 `strategy_params`，一次 `POST /api/backtest`
> 提交；walk-forward 一次 `POST /api/walkforward`。逐 bar 调用为零。

## 2. 关键时序

### 探索一轮
1. `POST /api/explore/runs` → 建 run（内存态）+ 返回 `runID`
2. 后台 goroutine 跑 loop：每轮 attempt → 组策略 → 一次 `POST /api/backtest`（core 的 `expression_template` + `strategy_params`）。异步 goroutine 的 ctx 必须保留入站 JWT（`WithBearerTokenInContext`），否则回测客户端 fail-closed。**出网请求另带两项运行级输入**（2026-12-07 补做）：
   - `initial_capital`：core 自 AD-3 起必填（未填与 0 都 400）。协议轮次取冻结的 `base_run_spec.initial_capital`（handler 放进 ctx，`WithInitialCapitalInContext`）；legacy 轮次用部署默认 1e6（与本仓 YAML 默认、core 旧默认同值，行为不变）。
   - `locked_params`：core 自 V-40.P2 起没有这个块就 400 `params_unlocked`（`fill_timing` / `slippage_rate` / `commission_rate` 三键全必填）。协议轮次原样声明冻结值（`WithLockedParamsInContext`）；技能显式声明的锁优先；**都没有就保持 nil** —— 缺锁是可见的 400，不代填一份自述的锁。
3. 每次 attempt 落 `ai.experiments`（**QT-17 ④ 起单写**）：`main.go` 把 `*aistore.Store` 直接注入 pipeline / explore 的 sink，双写适配器已删除；legacy `public.experiments` 在存量环境**停写并冻结**在 30 行（历史行已回填归档，行级对拍 0 差异），**core 的建表 DDL 已于 2026-11-10 随 `SVC-CORE-AI-RETIRE` 删除**（新环境无此表）。`parent_id` 因此直接在 `ai` 的 id 空间内自洽，不再需要 legacyID→aiID 映射
4. V3.0 M0-01 协议化研究（可选）：请求带 `protocol_ref` 时，**启动前**先读 orchestration 的 `GET /api/research/protocols/{id}/{version}` 与 data 的 `GET /internal/research/universes/{id}/{version}`（owner 读面给的是**身份 + `canonical`**；本仓把 canonical 原样还原成对象、补回 `content_hash` / `frozen_at` 两个派生字段后交契约严格解码：未知字段拒绝、hash 由契约重算比对 —— **本仓不重算 canonical、不自己算 hash**），并拒绝任何覆盖冻结字段的请求；随后每次 attempt 先 `POST .../replay`（幂等键 `run_id#seq`）取 `trial_id`，把契约 `research_context` 写进该次 experiment 的 `params`。replay 受理失败 ⇒ 该次 attempt 失败（`error` 带服务端原文）且 `research_context` 为 null，不伪造坐标；`research_context` 落库失败 ⇒ 该次 attempt 判失败并记 `params.degraded.research_context=failed`。owner 的非 2xx 按 `code` 分流成 401 / 403 / 404 / 409（hash / 预算 / 状态冲突三类分开）/ 503（依赖未装配），映射表见 `docs/api-schema.md` §1.1。无 `protocol_ref` 的旧请求在轮次读面标 `registration_mode=legacy_unfrozen`，不写 `research_context`（契约只有 retrospective 一态），行为不变、不可晋级。
5. **读回已落库的研究坐标（V3.0 M0 消费腿，2026-12-07）**：`GET /api/explore/runs/{runID}/research-contexts` 从 `ai.experiments` 读回每行的 `params->'research_context'`（原样 JSONB + 「键在不在」分开取），交 `research.Consume` 判三态 —— `present`（契约严格解码 + `Validate` 通过，可晋级）/ `legacy_unfrozen`（键不存在，旧轮次的合法形态，不可晋级）/ `invalid`（键存在但读不懂，账本漂移，原文进 `reason`，**不降级成 legacy**）。读面未装配或读库失败 ⇒ 503 `research_context_unavailable`，不给空数组冒充「没有坐标」。内存里的 run 重启即失，落库的行才是历史读面的真相源。
6. ui 订阅 `GET .../stream`：每 tick 推 `progress`（快照与轮询端点同形状）
7. 结束推 `complete`；`POST .../stop` 只停调度，不 cancel 正在跑的回测

### 候选生成与落库（DBT-18）
- `POST /api/explore/runs` 接受 `seed`（未传则墙上时钟，实际值回显并写入日志 / `ai.experiments.hypothesis`）和 `proposer=tpe|mcts`；两者都实现 `loop.Proposer`，编排层不变。
- `pkg/ai/mining.GenerateAndSave` 先完整生成候选，再调 `aistore.SaveFactorCandidates`；生成失败直接返回，**不落半成品**。落库是 `ai.factor_genes` 的单事务整批写入（upsert by id），不写 core 的 `public.factor_genes`。
- 候选生成不调用模型，因此没有 LLM 成本；LLM 提议器将来必须走 `pkg/ai/cost.go`。

### 研究域 / 因子假设读取
- `research.profile` / `research.conclusion` / `research.question` 与 `factor_hypothesis` 的**读面已切 `ai.*`**（自有 `aistore`）；`factor_hypothesis` 的 builtin 种子由本仓启动时 `ON CONFLICT DO NOTHING` 播种。研究域三表**目前没有写入方**（core 侧也无研究域 handler，真库 0 行）——将来接写时直写 `ai.*`，不得落 legacy `research.*`。**2026-11-10 起**：core 这四张表的 DDL 与只读实现已随 `SVC-CORE-AI-RETIRE` 删除，本仓是唯一 owner。

### 表达式校验与目录（QT-17 S3-c-4）
- `validate_factor` 工具（L1 闸门）把表达式发到 core 的 `POST /api/expression/validate`，把 `{valid,inputs,ast,error,stage}` 原样映射成 GateDecision；`valid=false` 是判定，非 200 是工具错误。
- 失败建议里的合法字段清单来自 `GET /api/expression/catalog`；`unavailable`（源表为空 / 未登记）字段**保留在目录里并点名禁用**，不会从数组消失。目录拉不到时建议明说清单缺失。
- 研究与策略生成的 DSL 语法段同样从 catalog 派生（按 core 的算子 category 分组；`source=group` 不是数据字段，不列）。
- L2 的因子值由 core 的 `POST /api/factor/compute` 按默认票池 × 2023 全年算出；NaN 比例与方差判定留在本仓。本仓进程内**没有** DSL parser / evaluator。

### MCP 只读调用（V-39 / E-V39-1、E-V39-2、E-V39-4）

> 现状：协议栈未选型，`pkg/ai/mcp` 只落地**能力边界与拒绝语义**，尚未挂到任何传输层（不监听端口、不解析 JSON-RPC 帧）。

顺序（每一步拒绝都写一行 `ai.mcp_tool_calls`）：

1. 主体是否存在（`capability` 未登记 ⇒ `Denial{kind=capability}`）；
2. 工具是否注册（未知 ⇒ `ErrToolNotRegistered`，记为 `outcome=error`，属调用失败不是策略拒绝）；
3. 副作用等级（`tools.Classify` ≠ `read` ⇒ `ErrWriteUnsupported`，**不降级**成只读执行、工具不运行）；
4. 主体白名单（`capability.Tools` ⇒ `Denial{kind=tool}`）；
5. 入参的路径 / 数据域（`CheckArgs` ⇒ `Denial{kind=path|data_scope}`）；
6. 限额 + 执行 + 审计（`pkg/ai.AuditGate.Call`：超限先阻断并记 `quota_rejected`；`Registry.Execute` 内部再做载荷检测与 schema 校验）；
7. schema 违规（`tools.ValidateArgs` ⇒ `ErrInvalidArgs`，点名字段/期望/收到，记 `outcome=error`）。

审计口径：`ai.mcp_tool_calls` 一行 = 一次尝试（`ok｜error｜denied｜unsupported｜quota_rejected`），只落入参 SHA-256 摘要；**审计写不进去时本次结果不算交付**（`ErrMCPAuditUnavailable`）。

### Skill 契约调用（V-40 / E-V40-2、E-V40-3、E-V40-4）

> 现状：契约是 **agent 内部契约**（`pkg/ai/skill`），不是跨仓 wire —— contracts 无 `SkillSpec`/`SkillRun`，analytics 无 `SkillReport`。队列宿主在 orch，均挂起（见 `docs/TASKS.md` 的三条 ⏸）。

顺序（每一步的拒绝都写一行 `ai.skill_runs`）：

1. 声明校验 `spec.Validate()`：技能名/版本/执行工具齐全；锁定参数非空键非 nil；输入不含与锁定参数同名项、类型在 `tools` 词表内；产物必须是声明了字段的 object；绑定工具在副作用表里不是 `admin` 级（未登记工具按 fail-closed 就是 admin）。不合格记 `spec_invalid`；
2. 调用校验 `run.validateAgainst(spec)`：技能名+版本必须与声明一致（版本与结果绑定）、`RunID` 与 `ModelVersion` 必填、输入里出现任何锁定参数键 ⇒ `LockedParamError`（同时可按 `ErrLockedParamOverride` / `ErrInvalidRun` 分类），其余输入走 `tools.ValidateArgs`。不合格记 `rejected`；
3. 合成入参 = 锁定参数 ⊕ 允许输入；算版本指纹 `BuildRepro`（skill/版本/工具/模型/参数摘要，参数按 JSON 键序规范化）。缺任一坐标 ⇒ `ErrNotReproducible`，不凑哈希；
4. 经 `tools.Registry.Execute` 执行（可执行载荷闸门 → 入参 schema 闸门 → 工具执行），**不旁路**；失败记 `error`；
5. 产物 JSON 规整 + 按声明逐字段校验（缺失/null/类型不符/非对象 ⇒ `ErrOutputSchema`，记 `output_invalid`）；
6. 写审计：`ok` 行带指纹、入参/产物摘要、`tool`、`data_version`、`model_version`；**审计写不进去则结果不算交付**（`ErrSkillAuditUnavailable`）。

审计口径：`ai.skill_runs` 一行 = 一次尝试（`ok｜error｜rejected｜spec_invalid｜output_invalid`），只落摘要与版本坐标；`tool` 是**绑定的执行体**（被拒绝时也记），不是成功调用流水；`data_version` 为空 = 未登记。

### 回测参数锁（V-40.P2 · E-V40-1 的 agent 腿）

core 的回测入口（同步 + 异步两条腿）现在要求每次请求都带 `locked_params`：不带 ⇒ 400 `params_unlocked`；声明值与本次 run 实际生效值不一致 ⇒ 400 `locked_params_drift`；未知键 / 缺项 / 野成交口径 ⇒ 400 `locked_params_invalid`。三个键必填：`fill_timing` / `slippage_rate` / `commission_rate`。

agent 侧的顺序：

1. **锁值唯一来源是 `SkillSpec.LockedParams`**（`pkg/ai/skill`）。工具层与 `pkg/ai/client` 都不代填默认值 —— 一份工具自带的默认值会让「锁定」变成没人校验的自述。
2. `backtest.run` 实现 `tools.LockedParamKeysProvider`，声明这三个键必须由技能锁定。`skill.Host` 在执行前检查 `SkillSpec.LockedParams` 是否覆盖它们：缺任一键 ⇒ `ErrSkillUnlocked`（审计记 `spec_invalid`），**请求不发出**。技能把它们声明成 `Inputs` 也不行（`SkillSpec.Validate` 禁止输入与锁定同名）。
3. 工具从入参取出三个口径，校验 `fill_timing` 在 `contracts.FillTiming` 枚举内，组装成 `client.LockedParams`，经 `builtin.LockedBacktestRunner`（生产实现 `cmd/ai.HTTPBacktestRunner`）随 `POST /api/backtest` 下发。执行体不支持锁 ⇒ 拒绝（fail-closed），不发无锁请求。
4. core 的三种拒绝码在 `pkg/ai/client` 分流：`ErrLockedParamsMissing` / `ErrLockedParamsInvalid` / `ErrLockedParamsDrift`，三者都仍可 `errors.Is(err, ErrBacktestRejected)` 归入 4xx 大类。`BacktestRejectedError.Retryable()` 只对 5xx 为真。

**`locked_params_drift` 不是普通 4xx**：它意味着锁被绕过或部署口径漂移（声明值 ≠ 实际生效值），同一请求重试只会重复踩线并把根因藏起来 —— 调用方必须按 `errors.Is(err, ErrLockedParamsDrift)` 分类并**停止重试**、上报口径不一致。

#### 校验回测（L3/L4 公式校验自己发起的回测）

锁值来源同理：**被校验对象的声明**（策略产物 / `SkillSpec.LockedParams`）。校验器不代填默认值，也不从部署配置里猜一份 —— 否则「锁定」会变成校验器自己的自述，还会掩盖「策略没声明测量口径」这个事实。入口是 `ValidateWithDeclaration(ctx, formula, level, declaration)`；不带声明的 `Validate` 等同于「没有声明」。三种情形：

1. **有声明**：`resolveLockDeclaration` 逐项解析三键（`fill_timing` 必须在 `contracts.FillTiming` 枚举内，费率必须是有限数值），组装成 `client.LockedParams`；L3 的请求体带 `locked_params`，L4 的**每个 walk-forward 窗口**都走 `LockedBacktestRunner.RunBacktestWithLockedParams`。`LockStatus=locked`。
2. **没声明 / 声明不全**：**不发请求**（发出去只会换回固定 400 `params_unlocked` / `locked_params_invalid`）。结论是「无法校验：策略未声明锁定口径（缺少 …）」并点名缺哪几个键，落在 `ValidationResult.LockIssues` + `Errors`、`LockStatus=unverifiable`、`Passed=false` —— 这是校验报告的结论，不是一条可以忽略的 warning，也不是工具错误。L3 已判 unverifiable 时 L4 不再重跑同一个坏口径。
3. **drift**：core 回 `locked_params_drift` ⇒ `LockStatus=drift`、错误按 `errors.Is(err, ErrLockedParamsDrift)` 分类、写进 `Errors` 而不是 `Warnings`、**不重试**（walk-forward 的粘性 `runErr` 也会立即停住后续窗口）。

调用方（pipeline）的口径与闸门：

- 声明来自 **run 级显式配置** `DiscoveryConfig.LockedParams`（用户没配就是没配，代码不补默认值）。本次实际使用的声明原样记进 `DiscoveryResult.LockedParams`，`Unverifiable` 记「因口径不可校验而没通过」的条数。
- `pipeline.validateFactors` 调 `ValidateGeneWithDeclaration`。**level ≥ L3 的校验必须 `LockStatus==locked` 才算通过**；`unverifiable` / `drift` / 压根没执行回测（没有回测客户端或执行体）一律 `rejected`，原因写进 `DiscoveryResult.Errors`：点名缺哪些键、以及去 `DiscoveryConfig.LockedParams` 配。没有声明的策略**不许**以「符合口径」的名义穿过校验阶段。

## 3. 失败模式（每一处 fail-closed 都要能指名）

| 失败点 | 症状 | 兜底 |
|---|---|---|
| core 回测不可达 / 5xx | attempt 失败 | 记录失败原因；不重试（重试只会把超时叠成更长的超时） |
| 表达式校验不可达 / 非 200 | `validate_factor` 返回工具错误 | **不**降级成 `valid=false`（服务没答 ≠ 公式不合法）；也不本地解析兜底 |
| 目录不可达 | 失败建议缺少字段清单 | 建议里明说「字段目录暂不可用」；不编造字段名 |
| 回测请求缺凭证 | 客户端 fail-closed，请求不发出 | 显式报「没有凭证」；不降级成匿名调用 |
| SSE 断线 | ui 看不到进度 | 只停推、不取消探索；客户端重连拿快照 |
| 双写不一致 | 切读后数据缺 | 双写期已结束；停写前已做一次全量回填 + 行级对拍（0 差异），此后旧表零增长 |
| 工具执行超时 | 卡住 pipeline | 每工具独立超时 + 归类为失败 |
| **工具入参夹带可执行载荷**（SQL / shell / 代码块 / 订单指令） | `Registry.Execute` 在调用工具**之前**拒绝，工具不运行（V-02.P6） | **不执行、不降级成「先跑再说」**：返回 400 `EXECUTABLE_PAYLOAD` + `tool`/`field`/`kind`/`marker`，命中特征进审计 |
| **MCP 调用越权 / 写工具 / 超限** | `pkg/ai/mcp.Server.CallTool` 在到达工具前拒绝（V-39.P1/P3） | **拒绝而不是降级**：写工具返回 `ErrWriteUnsupported`，越权返回 `ErrCapabilityDenied`，超限返回 `ErrMCPQuotaExceeded`；三种都留一行审计 |
| **入参不合 Tool 的 schema** | `tools.ValidateArgs` 在 `Registry.Execute` 里拒绝，工具不运行（V-39.P2） | 返回 `ErrInvalidArgs` + 字段名/期望类型/收到类型；不静默丢弃未知字段 |
| **MCP 审计写不进去** | 本次调用返回 `ErrMCPAuditUnavailable`（V-39.P5） | 不当成「成功且无审计」；工具错误与审计错误一并带出 |
| **技能调用覆盖锁定参数 / 声明不合法 / 产物缺字段** | `pkg/ai/skill.Host.Invoke` 在到达工具前拒绝，或产物校验判失败（V-40） | **拒绝而不是降级**：锁定参数覆盖 ⇒ `ErrLockedParamOverride`，声明坏 ⇒ `ErrInvalidSpec`，产物坏 ⇒ `ErrOutputSchema`；三类都留一行 `ai.skill_runs`，工具不执行或结果不交付 |
| **技能缺版本坐标 / 审计写不进去** | `ErrNotReproducible` / `ErrSkillAuditUnavailable`（V-40.P5/P6） | 不凑哈希、不当成「成功且无审计」；结果不交付 |
| **技能未声明回测锁定参数** | `ErrSkillUnlocked`（V-40.P2 agent 腿）：宿主在 `tools.Registry` 之前拒绝 | **不发出无锁请求**：缺 `fill_timing`/`slippage_rate`/`commission_rate` 任一即拒，审计记 `spec_invalid`；宁可本地失败，也不把「技能声明缺锁」记成「core 拒绝了一次运行」 |
| **core 报 `locked_params_drift`** | `ErrLockedParamsDrift`（`Retryable()==false`） | **不静默重试**：这是锁被覆盖 / 配置漂移，重试只会重复踩线；按口径不一致上报，而不是当参数错误吞掉 |
| **校验回测（L3/L4）没有锁定声明** | `ValidateWithDeclaration` 在发请求前判 `LockStatus=unverifiable`（V-40.P2 校验腿） | **不发无锁请求**：报告写「无法校验：策略未声明锁定口径（缺少 …）」+ `LockIssues`、`Passed=false`；这是校验结论，不当工具错误吞掉，也不降级成 warning |
| **AI 产物编译通过但没过 promote 闸门** | 链停在 `blocked_reason=promote_gate`，job 终态 `sandbox_rejected` | **不猜策略名、不本地兜底**：坐标由资产服务签发（QT-32-B）后仍不自动放行 —— promote 是人的闸门。资产服务那侧的 resolve/promote 才是判据来源 |
| **资产服务不可达 / 登记被拒 / 编译作业 failed** | job 终态 `sandbox_rejected`；`build_state` 保留 `passed`（编译确实过了），`blocked_reason` 留空，`build_error` 点名「资产登记失败」+ 上游诊断 | **没有坐标就不算登记成功**：不静默降级成「先跑起来再说」，也不把登记失败伪造成闸门拦下 |
| **留痕落点没装 / 写不进去** | job 终态 `sandbox_rejected`，错误点名 `chain sink not configured` 或 `ai.generation_chain` | LLM **一次都不调**：宁可这次不做，也不产出一份事后查不到的生成 |

## 4. 不变量（可被测试钉住的）

1. `ai.*` 与 core 旧表在停写切换时行级一致（回填归档 + `EXCEPT` 双向 0 差异，见 ODR-001）；停写后 `public.experiments` 行数与序列不再前进。**2026-11-10 起** core DDL 已退役：存量环境该表仍在但冻结，新环境不存在（`experiment_stopwrite_integration_test.go` 用 `to_regclass` 判在不在，两种环境都验）。
2. 同一实验配置 → 同一结果（引擎确定性 + 三 hash 留痕）。
3. 断线不影响 run 的生命周期。
4. 本仓生产代码不出现 `pkg/storage` 的 import——**白名单已清零（QT-17 ③，2026-10-25）**：仪器域不再 import core，交易日历改走 tellurion-data 的 `GET /api/v1/trading/calendar`（凭证从入站请求转发），上市窗口无服务提供（core QT-67 已随 `SVC-CORE-DATA-RETIRE` 退役），由 `internal/repoguard` AST 护栏钉住；**QT-17 S3-d 起全仓源码对 core 的 import 字面量归零**（`grep '"tellurion/'` 无命中），`replace` 已删除。
5. **未过 promote 闸门的 AI 产物不进回测**（QT-32-A）：`pkg/copilot` 的生产源码里不出现 `plugin.Open` / `"generated-strategy"` / `RunBacktest(` 三种形状，由 `TestQT32A_NoFabricatedStrategyPathInProductionSource` 读源码钉住（守卫自身的牙齿靠破坏验证取证，见 `docs/TASKS.md` QT-32-A 施工记录）。
6. **每一次生成都留下一条链**（QT-32-A）：留痕写不进去就中止，不产出无法复查的产物；`ai.generation_chain` 的 `INSERT / SELECT / DO UPDATE` 三处列清单由静态护栏与 DDL 逐列对拍（`pkg/aistore/generation_chain_sql_test.go`）。
7. **链上的资产坐标只能来自资产服务**（QT-32-B）：`strategy_id` / `version_hash` / `artifact_hash` 由 `pkg/ai/client` 从 `POST /api/strategies` → `PUT .../source`（→ `POST .../build` + 轮询）取回，本仓不算；未注入登记端口则编译通过也中止（`TestQT32B_NilRegistrarFailsClosedAfterBuild`），登记失败不会被写成 `blocked_reason=promote_gate`（`TestQT32B_RegistrationFailureIsNotGateBlock`）。

## 5. 与契约文档的关系

- 表结构 → `docs/db-schema.md`
- 接口形状 → `docs/api-schema.md`
- 本文件只讲**流向与顺序**，不重复字段定义。

## 4.1 Copilot 编译腿（阶段 4，2026-12-12）

```
LLM 生成源码 → copilot 写作业目录（TMPDIR=/work/tmp，共享卷）
   → BuildExecutor（进程内 runner 或 RemoteBuildExecutor）
   → [远端] POST /v1/exec {argv:["go","build",...], dir, env} → ai-build-sandbox
        ├─ 白名单：只允许 go build；绝对路径必须在 /work 内；拒 -toolexec/-exec/-overlay
        ├─ infrastructure：仅 internal 网络（无出网）、只读根、cap_drop ALL、30s/1GiB
        └─ 返回 {exit_code, stdout, stderr, timed_out}
   → 失败原因回给生成循环（stderr 原文），产物留在共享卷由 copilot 清理
```

- 选择规则：`COPILOT_BUILD_SANDBOX_URL` 非空 ⇒ 远端；空 ⇒ 进程内 runner（仅 CI / 开发机）。
- 沙箱**不**替代资产服务的编译门：这里只是本地预检，真编译仍在 `tellurion-strategy`。
