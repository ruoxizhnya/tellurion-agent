// Package aistore owns the `ai` PostgreSQL schema: its DDL, its migration
// entry, and (from QT-17 ② onward) the reads/writes of experiment-domain data.
//
// Ownership ruling: ADR-D10
// (tellurion:docs/design/qt-decoupling/target-module-topology.md §ADR-D10) moves
// experiment-domain data from core to this repository. The tables below are a
// verbatim port of the existing core definitions
// (tellurion:pkg/storage/postgres.go — experiments :424, research :361-398,
// factor_genes :930, strategy_genes :954); only the schema prefix changes:
//
//	public.experiments    → ai.experiments
//	public.factor_genes   → ai.factor_genes
//	public.strategy_genes → ai.strategy_genes
//	public.factor_hypothesis → ai.factor_hypothesis
//	research.profile      → ai.research_profile
//	research.conclusion   → ai.research_conclusion
//	research.question     → ai.research_question
//
// The core tables stay in place (read-only, no longer written since the QT-17 ④
// stop-write switch on 2026-10-24); this schema is additive and never drops or
// rewrites them.
//
// Table names and columns are copied from core, never inferred from Go type
// names: the drift test next to this file compares both sides and fails when
// they diverge.
package aistore

// Schema is the PostgreSQL schema this repository owns.
const Schema = "ai"

// Tables lists every table the `ai` schema owns, in creation order. It is the
// checked-in claim that the drift test compares against Statements() and against
// core's DDL.
//
// All but the last one are QT-17 ports of core tables (see coreToAI in the drift
// test). `ai.generation_chain` is NOT a port — nothing in core ever recorded an
// AI generation, so there is no core column set to match. It is declared as
// agent-owned there, never silently omitted here.
var Tables = []string{
	"ai.experiments",
	"ai.research_profile",
	"ai.research_conclusion",
	"ai.research_question",
	"ai.factor_genes",
	"ai.strategy_genes",
	"ai.factor_hypothesis",
	"ai.generation_chain",
	"ai.adoption_ledger",
	"ai.ai_costs",
	"ai.explore_marks",
	"ai.mcp_tool_calls",
	"ai.skill_runs",
	"ai.experience",
	"ai.experience_decisions",
	"ai.lock_bindings",
}

// statements is the execution truth: idempotent DDL, executed in order by
// Migrate. It follows core's mechanism (no migration table, no down, no
// execution record — see tellurion:docs/migrations/README.md for the trade-off),
// so every statement must be safe to run on an empty database and on an
// already-migrated one.
var statements = []string{
	`CREATE SCHEMA IF NOT EXISTS ai`,

	// experiments — core public.experiments (:424). parent_id self-reference is
	// rewritten to the ai schema; a cross-schema FK would pin the new table to
	// the table we intend to retire.
	`CREATE TABLE IF NOT EXISTS ai.experiments (
		id            BIGSERIAL PRIMARY KEY,
		run_id        VARCHAR(64)  NOT NULL,
		seq           INT          NOT NULL,
		parent_id     BIGINT       REFERENCES ai.experiments(id) ON DELETE SET NULL,
		hypothesis    TEXT,
		params        JSONB        NOT NULL DEFAULT '{}',
		dataset_split VARCHAR(16)  NOT NULL DEFAULT 'train',
		strategy_name VARCHAR(100),
		expression    TEXT,
		status        VARCHAR(16)  NOT NULL DEFAULT 'running',
		metrics       JSONB,
		verdict       JSONB,
		error_message TEXT,
		created_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
		finished_at   TIMESTAMPTZ,
		UNIQUE (run_id, seq)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_experiments_run_seq ON ai.experiments(run_id, seq)`,

	// research domain — core research.profile/conclusion/question (:361-398).
	`CREATE TABLE IF NOT EXISTS ai.research_profile (
		ticker VARCHAR(20) PRIMARY KEY,
		name VARCHAR(100) NOT NULL,
		schema_version INT NOT NULL DEFAULT 1,
		source_file TEXT,
		source_mtime TIMESTAMPTZ,
		last_researched DATE,
		needs_review BOOLEAN NOT NULL DEFAULT FALSE,
		review_reason TEXT,
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE TABLE IF NOT EXISTS ai.research_conclusion (
		ticker VARCHAR(20) NOT NULL REFERENCES ai.research_profile(ticker) ON DELETE CASCADE,
		conclusion_id VARCHAR(16) NOT NULL,
		title TEXT NOT NULL,
		body TEXT,
		as_of VARCHAR(16),
		confidence VARCHAR(8),
		status VARCHAR(16) NOT NULL DEFAULT 'active',
		citations JSONB NOT NULL DEFAULT '[]',
		evidence_pointer TEXT,
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (ticker, conclusion_id)
	)`,
	`CREATE TABLE IF NOT EXISTS ai.research_question (
		ticker VARCHAR(20) NOT NULL REFERENCES ai.research_profile(ticker) ON DELETE CASCADE,
		question_id VARCHAR(16) NOT NULL,
		text TEXT NOT NULL,
		status VARCHAR(16) NOT NULL DEFAULT 'open',
		raised_at VARCHAR(16),
		PRIMARY KEY (ticker, question_id)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_research_conclusion_ticker ON ai.research_conclusion(ticker)`,
	`CREATE INDEX IF NOT EXISTS idx_research_conclusion_status ON ai.research_conclusion(status)`,
	`CREATE INDEX IF NOT EXISTS idx_research_question_ticker ON ai.research_question(ticker)`,
	`CREATE INDEX IF NOT EXISTS idx_research_question_status ON ai.research_question(status)`,
	`CREATE INDEX IF NOT EXISTS idx_research_profile_needs_review ON ai.research_profile(needs_review) WHERE needs_review = TRUE`,

	// Gene pools — core public.factor_genes (:930) / public.strategy_genes (:954).
	`CREATE TABLE IF NOT EXISTS ai.factor_genes (
		id          VARCHAR(50) PRIMARY KEY,
		name        VARCHAR(100) NOT NULL,
		category    VARCHAR(30) NOT NULL,
		formula     TEXT NOT NULL,
		description TEXT,
		rationale   TEXT,
		ic          DOUBLE PRECISION DEFAULT 0,
		ir          DOUBLE PRECISION DEFAULT 0,
		turnover    DOUBLE PRECISION DEFAULT 0,
		sharpe      DOUBLE PRECISION DEFAULT 0,
		fitness     DOUBLE PRECISION DEFAULT 0,
		generation  INTEGER DEFAULT 0,
		parent_ids  JSONB DEFAULT '[]',
		status      VARCHAR(20) DEFAULT 'pending',
		created_at  TIMESTAMPTZ DEFAULT NOW(),
		updated_at  TIMESTAMPTZ DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_factor_genes_category ON ai.factor_genes(category)`,
	`CREATE INDEX IF NOT EXISTS idx_factor_genes_status ON ai.factor_genes(status)`,
	`CREATE INDEX IF NOT EXISTS idx_factor_genes_fitness ON ai.factor_genes(fitness DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_factor_genes_cat_status ON ai.factor_genes(category, status)`,

	`CREATE TABLE IF NOT EXISTS ai.strategy_genes (
		id            VARCHAR(50) PRIMARY KEY,
		name          VARCHAR(100) NOT NULL,
		description   TEXT,
		strategy_type VARCHAR(30) NOT NULL,
		code          TEXT,
		params        JSONB DEFAULT '{}',
		factor_ids    JSONB DEFAULT '[]',
		parent_ids    JSONB DEFAULT '[]',
		total_return  DOUBLE PRECISION DEFAULT 0,
		sharpe        DOUBLE PRECISION DEFAULT 0,
		max_drawdown  DOUBLE PRECISION DEFAULT 0,
		win_rate      DOUBLE PRECISION DEFAULT 0,
		fitness       DOUBLE PRECISION DEFAULT 0,
		generation    INTEGER DEFAULT 0,
		status        VARCHAR(20) DEFAULT 'pending',
		created_at    TIMESTAMPTZ DEFAULT NOW(),
		updated_at    TIMESTAMPTZ DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_strategy_genes_type ON ai.strategy_genes(strategy_type)`,
	`CREATE INDEX IF NOT EXISTS idx_strategy_genes_status ON ai.strategy_genes(status)`,
	`CREATE INDEX IF NOT EXISTS idx_strategy_genes_fitness ON ai.strategy_genes(fitness DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_strategy_genes_type_status ON ai.strategy_genes(strategy_type, status)`,

	// factor_hypothesis — core public.factor_hypothesis (Migration 032, P2-3).
	// 因子的假设来源（「这个因子凭什么有效」）。factor_name 做主键、覆盖式
	// 更新的语义在 store 的 SQL 里，与 core 逐字同款。
	`CREATE TABLE IF NOT EXISTS ai.factor_hypothesis (
		factor_name  VARCHAR(32) PRIMARY KEY,
		source_kind  VARCHAR(24) NOT NULL,
		hypothesis   TEXT        NOT NULL,
		reference    TEXT,
		created_at   TIMESTAMPTZ DEFAULT NOW(),
		updated_at   TIMESTAMPTZ DEFAULT NOW()
	)`,

	// generation_chain — QT-32-A（本仓自持，core 无对应表）。
	//
	// 一次 AI 生成的证据链：人给的意图（prompt + 回测区间）、LLM 产出的源码、
	// 源码指纹、静态闸与编译的结论、以及链断在哪一环、为什么断。此前这些
	// 只活在内存里的 job 和一个用完即删的临时目录里，进程一重启那次生成
	// 就从未发生过。
	//
	// 主键是 (job_id, attempt) 而不是 job_id：**每次编译尝试一行**。重试会让 LLM
	// 交出另一份字节、另一个指纹；只留最后一版就把「中间试过什么」抹掉了，
	// 而那正是复查生成质量时要看的东西。
	//
	// 四条口径是刻意的：
	//   - `source_sha256` **不是** version_hash 也不是 artifact_hash。前者按
	//     tellurion-contracts:engine/provenance.go:65 需要资产服务签发的
	//     strategy_id，后者按 :39 只覆盖编译产物字节。这里存的是**同一行
	//     source** 的 sha256，用途是指纹与篡改检测，不充当执行真相。
	//   - `strategy_id` / `version_hash` / `artifact_hash` 是资产服务**签发**的
	//     原值（QT-32-B），本仓只照抄、不自己算。dsl / builtin / external 载体
	//     不产字节码，`artifact_hash` 因此为空。
	//   - **没有 promote 结论列**。闸门结论的真相在
	//     tellurion-strategy:internal/asset/ddl.go 的 strategy_artifacts.status
	//     状态机；在这里再存一份就是两处真相，且一定会漂移。
	//   - `blocked_reason` 为空 = 链没被拦；非空 = 点名是哪一道闸把链停下的。
	//     被拦时回测区间照样留着 —— 「当时人要求跑什么」也是链上的一环。
	`CREATE TABLE IF NOT EXISTS ai.generation_chain (
		job_id         VARCHAR(64) NOT NULL,
		attempt        INT         NOT NULL,
		prompt         TEXT        NOT NULL,
		universe       VARCHAR(64),
		start_date     VARCHAR(16),
		end_date       VARCHAR(16),
		source         TEXT,
		source_sha256  CHAR(64),
		strategy_id    VARCHAR(64),
		asset_carrier  VARCHAR(16),
		version_hash   CHAR(64),
		artifact_hash  CHAR(64),
		build_state    VARCHAR(16) NOT NULL DEFAULT 'none' CHECK (build_state IN ('none','failed','passed')),
		build_error    TEXT,
		blocked_reason VARCHAR(32),
		created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (job_id, attempt)
	)`,

	// QT-32-B 的坐标列是后加的：老库里表已存在，CREATE TABLE IF NOT EXISTS
	// 不会补列，所以每条都要一条幂等 ALTER（core 式迁移没有版本表，见
	// Migrate 的注释）。新库上这两处共存，效果相同。
	`ALTER TABLE ai.generation_chain ADD COLUMN IF NOT EXISTS strategy_id VARCHAR(64)`,
	`ALTER TABLE ai.generation_chain ADD COLUMN IF NOT EXISTS asset_carrier VARCHAR(16)`,
	`ALTER TABLE ai.generation_chain ADD COLUMN IF NOT EXISTS version_hash CHAR(64)`,
	`ALTER TABLE ai.generation_chain ADD COLUMN IF NOT EXISTS artifact_hash CHAR(64)`,

	// adoption_ledger — AGENT-INTERVENTION-ADOPTION-LEDGER（本仓自持，core 无
	// 对应表）。
	//
	// 「人工干预 → 采纳 → holdout 对账」的持久台账。此前 ADR-023 要求考核
	// 校准误差（声称 60% 应实际命中 50–70%），但没有任何一行数据能算它。
	//
	// 口径（写死，读面不得自行解释）：
	//   - 一行 = 一个提案的一次人工裁决；proposal_id 唯一，重复裁决拒收
	//     （不覆盖，决策不可回写）。
	//   - `claimed_confidence` 是提案方自报的命中概率，0..1；校准的基准。
	//   - `is_holdout = TRUE` 的行是留出的对账集：只单独报命中率，**永不**
	//     混进校准集（否则就是拿同一批数据既拟合又验收）。
	//   - `outcome_hit` 为空 = 结果还没回填，不计入任何分母，单列 pending；
	//     非空时 `resolved_at` 同步落时间。
	`CREATE TABLE IF NOT EXISTS ai.adoption_ledger (
		id                 BIGSERIAL PRIMARY KEY,
		proposal_id        VARCHAR(128) NOT NULL UNIQUE,
		actor              VARCHAR(100) NOT NULL,
		intervention       TEXT         NOT NULL DEFAULT '',
		adopted            BOOLEAN      NOT NULL,
		claimed_confidence DOUBLE PRECISION NOT NULL CHECK (claimed_confidence >= 0 AND claimed_confidence <= 1),
		is_holdout         BOOLEAN      NOT NULL DEFAULT FALSE,
		outcome_hit        BOOLEAN,
		result_ref         VARCHAR(128) NOT NULL DEFAULT '',
		created_at         TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
		resolved_at        TIMESTAMPTZ
	)`,
	`CREATE INDEX IF NOT EXISTS idx_adoption_ledger_holdout ON ai.adoption_ledger(is_holdout)`,

	// ai_costs — AGENT-LLM-BUDGET-GATE：P1-14 口径里那张「日 × 模型」成本表
	// 的真写者。此前只有进程内 map（重启归零），没有任何行落库，预算闸无从
	// 判起。
	//
	// 口径：一行 = 一个 UTC 日 × 一个模型；每次 LLM 调用 upsert 累加
	// token 与 USD（`calls` 同步 +1）。日累计 = SUM(cost_usd) WHERE day=$1。
	// 单价由 pkg/ai.CostTable 决定（默认表写死，未命中走 fallback）。
	`CREATE TABLE IF NOT EXISTS ai.ai_costs (
		day               DATE         NOT NULL,
		model             VARCHAR(100) NOT NULL,
		prompt_tokens     BIGINT       NOT NULL DEFAULT 0,
		completion_tokens BIGINT       NOT NULL DEFAULT 0,
		cost_usd          DOUBLE PRECISION NOT NULL DEFAULT 0,
		calls             BIGINT       NOT NULL DEFAULT 0,
		updated_at        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
		PRIMARY KEY (day, model)
	)`,

	// explore_marks — AGENT-EXPLORE-INTERVENTIONS（G4 标记，本仓自持）。
	//
	// 「结果流上的轻量标注」：一行 = 某次尝试上的一次人工标记。它不是裁决
	// （采纳台账），不参与校准，也不改运行态；用途是把「我想围绕它多试 /
	// 我想提它的权重」这件事留下来，重启后仍在。
	//
	// 口径：
	//   - kind 只有 derive（派生子 run）与 promote（提升权重）两种，写面校验；
	//   - (run_id, attempt_seq) 指向 explore 的运行态坐标，不设外键 —— 运行态
	//     是内存态（D10=b），重启后坐标仍应可查；
	//   - experiment_id 是该次尝试在 ai.experiments 的行 ID（0 = 当时没落库），
	//     便于把标注 join 回证据；
	//   - 同一坐标允许重复标记（标注是流水，不是唯一决策）。
	`CREATE TABLE IF NOT EXISTS ai.explore_marks (
		id            BIGSERIAL PRIMARY KEY,
		run_id        VARCHAR(64)  NOT NULL,
		attempt_seq   INT          NOT NULL,
		kind          VARCHAR(16)  NOT NULL CHECK (kind IN ('derive','promote')),
		note          TEXT         NOT NULL DEFAULT '',
		actor         VARCHAR(100) NOT NULL DEFAULT '',
		experiment_id BIGINT       NOT NULL DEFAULT 0,
		created_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_explore_marks_run ON ai.explore_marks(run_id, attempt_seq)`,

	// mcp_tool_calls — V-39.P5（E-V39-4）：MCP 工具调用的审计流水。
	//
	// 口径：一行 = 一次调用尝试，**成败都记**（ok / error / denied /
	// unsupported / quota_rejected）。失败的调用正是最需要留证的那一类，
	// 所以它不随成功路径一起被跳过。
	//
	// 只落入参摘要（args_digest），不落原始入参：审计要能追溯，不承担回放。
	// called_at 由调用方给（可注入时钟），零值走当前 UTC 时间。
	`CREATE TABLE IF NOT EXISTS ai.mcp_tool_calls (
		id          BIGSERIAL PRIMARY KEY,
		capability  VARCHAR(100) NOT NULL,
		tool        VARCHAR(100) NOT NULL,
		args_digest CHAR(64)     NOT NULL DEFAULT '',
		outcome     VARCHAR(24)  NOT NULL CHECK (outcome IN ('ok','error','denied','unsupported','quota_rejected')),
		error_text  TEXT         NOT NULL DEFAULT '',
		duration_ms BIGINT       NOT NULL DEFAULT 0,
		called_at   TIMESTAMPTZ  NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_mcp_tool_calls_caller ON ai.mcp_tool_calls(capability, called_at)`,

	// skill_runs — V-40.P6（E-V40-4）：技能调用审计流水。
	//
	// 一行 = 一次调用尝试，**成败都记**（ok / error / rejected / spec_invalid /
	// output_invalid）。被拒绝的调用（覆盖锁定参数、声明不合法）正是最需要
	// 留证的一类，不随成功路径一起跳过。
	//
	// 只落摘要与版本坐标，不落原始入参 / 产物：审计要能追溯，不承担回放。
	//   - tool 是技能**绑定**的执行体；被拒绝时也记，便于排障看出它想跑什么；
	//   - data_version 为空 = 未登记（不填 0、不冒充版本）；
	//   - fingerprint 为版本指纹（skill/版本/工具/模型/参数），空 = 拒绝发生在
	//     复现坐标算出之前。
	`CREATE TABLE IF NOT EXISTS ai.skill_runs (
		id             BIGSERIAL PRIMARY KEY,
		skill_name     VARCHAR(100) NOT NULL,
		skill_version  VARCHAR(64)  NOT NULL DEFAULT '',
		run_id         VARCHAR(64)  NOT NULL,
		fingerprint    VARCHAR(64)  NOT NULL DEFAULT '',
		inputs_digest  VARCHAR(64)  NOT NULL DEFAULT '',
		output_digest  VARCHAR(64)  NOT NULL DEFAULT '',
		tool           VARCHAR(100) NOT NULL DEFAULT '',
		data_version   VARCHAR(128) NOT NULL DEFAULT '',
		model_version  VARCHAR(128) NOT NULL DEFAULT '',
		outcome        VARCHAR(24)  NOT NULL CHECK (outcome IN ('ok','error','rejected','spec_invalid','output_invalid')),
		error_text     TEXT         NOT NULL DEFAULT '',
		duration_ms    BIGINT       NOT NULL DEFAULT 0,
		started_at     TIMESTAMPTZ  NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_skill_runs_skill ON ai.skill_runs(skill_name, started_at)`,
	`CREATE INDEX IF NOT EXISTS idx_skill_runs_run ON ai.skill_runs(run_id)`,

	// experience — V-41 P4/P5 的持久化腿（本仓自持，core 无对应表）。
	//
	// 一行 = 一条经验记忆。三条口径是写死的：
	//   - 没有 provenance（source + ref_id）的条目**不入库**：说不清从哪次实验 /
	//     回测来的经验无法复核。准入规则在 pkg/ai/memory.ValidateEntry，内存与
	//     持久化共用同一份，不在这里另写一遍。
	//   - `valid_until` 为空 = 不过期。过期条目**不删** —— 它仍要能解释「当时
	//     为什么这么判」；召回时进 Expired，不参与矛盾判定。
	//   - `claim_key` 是矛盾检出的对齐键：同一键下成功与失败并存必须报
	//     Conflicts，**不得**按 recorded_at 取最新（「新」不等于「对」）。
	`CREATE TABLE IF NOT EXISTS ai.experience (
		id          VARCHAR(32) PRIMARY KEY,
		claim_key   TEXT        NOT NULL,
		regime      VARCHAR(32) NOT NULL DEFAULT '',
		outcome     VARCHAR(16) NOT NULL CHECK (outcome IN ('success','failure')),
		explanation TEXT        NOT NULL,
		prov_source VARCHAR(32) NOT NULL,
		prov_ref_id TEXT        NOT NULL,
		prov_run_id VARCHAR(64) NOT NULL DEFAULT '',
		prov_at     TIMESTAMPTZ NOT NULL,
		prov_note   TEXT        NOT NULL DEFAULT '',
		recorded_at TIMESTAMPTZ NOT NULL,
		valid_until TIMESTAMPTZ
	)`,
	`CREATE INDEX IF NOT EXISTS idx_experience_claim ON ai.experience(claim_key, recorded_at DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_experience_regime ON ai.experience(regime, recorded_at DESC)`,

	// experience_decisions — 归因账本：「哪条记忆影响了哪个决策」。
	//
	// 一行 = 一个决策坐标（run_id#seq）。三条口径：
	//   - 决策 ID 唯一，归属集合**不可改写**（同一 ID 换一组引用 = 篡改归因）；
	//   - `entry_ids` 必须指向已存在的记忆行（写面校验，不做悬空引用）；
	//   - 用 TEXT[] 而不是子表：一条决策通常引用个位数条目，反向查询靠 GIN
	//     `@>` 即可，不需要为此多一张 join 表。
	`CREATE TABLE IF NOT EXISTS ai.experience_decisions (
		decision_id VARCHAR(160) PRIMARY KEY,
		run_id      VARCHAR(64)  NOT NULL DEFAULT '',
		seq         INT          NOT NULL DEFAULT 0,
		summary     TEXT         NOT NULL DEFAULT '',
		entry_ids   TEXT[]       NOT NULL,
		created_at  TIMESTAMPTZ  NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_experience_decisions_run ON ai.experience_decisions(run_id, seq)`,
	`CREATE INDEX IF NOT EXISTS idx_experience_decisions_refs ON ai.experience_decisions USING GIN (entry_ids)`,

	// lock_bindings — 跨进程的锁绑定台账（V-40 候选 A 的持久化腿）。
	//
	// 一行 = 一个策略版本**唯一**的锁定口径。三条口径写死在这里：
	//   - `strategy_version` 是主键：同版本不能有第二行，冲突只能被拒；
	//   - 只增不改：全仓没有 UPDATE / DELETE 该表的路径（写面是
	//     INSERT ... ON CONFLICT DO NOTHING 后回读比对，见 lock_bindings.go）；
	//   - 读不到表（连不上 / 表缺）= 不知道有没有冲突 ⇒ 调用方必须拒跑，
	//     不能把「读失败」当成「没有冲突」。
	`CREATE TABLE IF NOT EXISTS ai.lock_bindings (
		strategy_version TEXT PRIMARY KEY,
		fingerprint      TEXT NOT NULL,
		fill_timing      TEXT NOT NULL,
		slippage_rate    DOUBLE PRECISION NOT NULL,
		commission_rate  DOUBLE PRECISION NOT NULL,
		run_id           VARCHAR(64) NOT NULL DEFAULT '',
		created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`,
	`CREATE INDEX IF NOT EXISTS idx_lock_bindings_fingerprint ON ai.lock_bindings(fingerprint)`,
}

// Statements returns a copy of the DDL in execution order. Mutating the result
// cannot change what Migrate runs.
func Statements() []string {
	out := make([]string, len(statements))
	copy(out, statements)
	return out
}
