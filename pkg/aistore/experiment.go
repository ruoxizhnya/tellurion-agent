package aistore

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// 实验日志（P1-1）——core public.experiments 的 ai.* 自持版。
//
// 语义逐条对照 tellurion:pkg/storage/experiments.go 搬入（QT-17 ②）：失败也
// 落行、running 是「被叫停」的合法终态、两步写（先落行再补参数）。这一层
// 只做存取，不做判断：不评最优、不排序、不打分。

// 实验状态。running 是初始态；进程存活期间它也是「被叫停」的合法终态 ——
// 中途叫停的实验停在 running，那正是回路断在哪一步的证据。
//
// AGENT-EXPLORE-STATE-REAP（D10=b）起补一条：**跨进程重启后**，没有任何
// 存活的所有者会再收尾这些行，它们由启动期收尸统一标记为 failed/orphan
// （见 ReapRunningExperimentsBefore）。所以「running 的终态语义」只在一个
// 进程生命周期内成立；跨重启的遗留不是证据，是孤儿。
const (
	ExperimentStatusRunning   = "running"
	ExperimentStatusCompleted = "completed"
	ExperimentStatusFailed    = "failed"
)

// ExperimentOrphanReason 是启动期收尸写进 error_message 的固定原因。
// 观察面按它区分「跑失败」与「进程崩了没跑完」。
const ExperimentOrphanReason = "orphaned: process restarted before the attempt completed"

// 数据集划分。一次尝试必须说清自己用的是哪份数据，否则保留期验证无从谈起。
const (
	DatasetSplitTrain = "train"
	DatasetSplitHold  = "hold"
	DatasetSplitTest  = "test"
)

// Experiment 是一次尝试的完整记录。
type Experiment struct {
	ID           int64
	RunID        string
	Seq          int
	ParentID     *int64
	Hypothesis   string
	Params       map[string]any
	DatasetSplit string
	StrategyName string
	Expression   string
	Status       string
	Metrics      *ExperimentMetrics
	// Verdict 是验证器链的裁决（P2-9），原样存 JSONB。类型是 json.RawMessage
	// 而不是具体校验类型：库里要的是一份能读的证据，反序列化由读的那侧决定。
	Verdict    json.RawMessage
	Error      string
	CreatedAt  time.Time
	FinishedAt *time.Time
}

// ExperimentMetrics 是一次尝试的产出指标。
type ExperimentMetrics struct {
	SharpeRatio float64 `json:"sharpe_ratio"`
	TotalReturn float64 `json:"total_return"`
	TotalTrades int     `json:"total_trades"`
}

// ExperimentUpdate 补写「试了什么」。零值字段表示「不改」（SQL 侧 COALESCE）。
type ExperimentUpdate struct {
	Params       map[string]any
	StrategyName string
	Expression   string
}

// ── 降级状态（v2：降级与未评估必须可见）────────────────────────────────
//
// 落在 params.degraded 而不是新列：ai.experiments 是 core 表的逐字移植，
// drift 测试要求列集合与 core 一致；params 本就是「这次试了什么」的 JSONB，
// 降级（例如模型 402 后改用规则解析）正是「试了什么」的一部分。
//
// 状态取值刻意做成可 SQL 判定的短枚举，避免「日志里有、库里查不到」：
//
//	params->'degraded'->'intent'->>'state'
const (
	// DegradedOK 该环节正常完成。
	DegradedOK = "ok"
	// DegradedDisabled 该环节未启用（没配 key / 没有叙述者）。
	DegradedDisabled = "disabled"
	// DegradedSkipped 有配置但没有可评估的对象（例如本轮没有通过验证的候选）。
	DegradedSkipped = "skipped"
	// DegradedFailed 尝试了但失败（HTTP 402、返回不可解析等）。
	DegradedFailed = "failed"
)

// DegradedStep 是一个环节的降级状态。
//
// State 为空等价于「没记录」——那是缺陷，不是正常值：所有经过该环节的尝试
// 都必须显式落一个状态。
type DegradedStep struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

// Degradation 是一次尝试里各环节的降级状态（键：intent / expression / code_artifact / causal）。
type Degradation map[string]DegradedStep

// Set 记录一个环节的状态。
func (d Degradation) Set(key, state, reason string) {
	if d == nil {
		return
	}
	d[key] = DegradedStep{State: state, Reason: reason}
}

// MergeDegradation 把降级状态并进 params.degraded（JSONB 合并，不覆盖其他环节）。
//
// 用合并而不是覆盖：意图/代码产物由 pipeline 写，因果叙述由探索收尾时补写，
// 谁后写都不该把别人的状态抹掉。id 为 0（没有日志落点）静默跳过。
func (s *Store) MergeDegradation(ctx context.Context, id int64, patch json.RawMessage) error {
	if id == 0 || len(patch) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE ai.experiments
		SET params = COALESCE(params, '{}'::jsonb)
			|| jsonb_build_object(
				'degraded',
				COALESCE(params->'degraded', '{}'::jsonb) || $2::jsonb)
		WHERE id = $1
	`, id, string(patch))
	if err != nil {
		return fmt.Errorf("failed to merge experiment degradation: %w", err)
	}
	return nil
}

// InsertExperiment 开一次尝试，返回自增 ID。初始状态恒为 running：「开始了
// 但没结果」必须先落库，否则进程一崩，这次尝试就从未存在过。
func (s *Store) InsertExperiment(ctx context.Context, e *Experiment) (int64, error) {
	params, err := marshalJSONBObject(e.Params)
	if err != nil {
		return 0, fmt.Errorf("failed to encode experiment params: %w", err)
	}
	split := e.DatasetSplit
	if split == "" {
		split = DatasetSplitTrain
	}

	var id int64
	err = s.pool.QueryRow(ctx, `
		INSERT INTO ai.experiments
			(run_id, seq, parent_id, hypothesis, params, dataset_split,
			 strategy_name, expression, status, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NOW())
		RETURNING id
	`, e.RunID, e.Seq, e.ParentID, e.Hypothesis, params, split,
		e.StrategyName, e.Expression, ExperimentStatusRunning,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("failed to insert experiment: %w", err)
	}
	return id, nil
}

// UpdateExperiment 把「试了什么」补进已存在的那一行。id 为 0 表示这一轮没有
// 日志落点（例如 sink 写入失败），静默跳过。
func (s *Store) UpdateExperiment(ctx context.Context, id int64, u ExperimentUpdate) error {
	if id == 0 {
		return nil
	}
	var params []byte
	if u.Params != nil {
		b, err := marshalJSONBObject(u.Params)
		if err != nil {
			return fmt.Errorf("failed to encode experiment params: %w", err)
		}
		params = b
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE ai.experiments SET
			params        = COALESCE($2, params),
			strategy_name = COALESCE($3, strategy_name),
			expression    = COALESCE($4, expression)
		WHERE id = $1
	`, id, params, nullableString(u.StrategyName), nullableString(u.Expression))
	if err != nil {
		return fmt.Errorf("failed to update experiment: %w", err)
	}
	return nil
}

// CompleteExperiment 收尾一次尝试：errMsg 非空落 failed（metrics 置空），
// 否则 completed。两者都要落 —— 失败尤其要落。
func (s *Store) CompleteExperiment(ctx context.Context, id int64, m *ExperimentMetrics, errMsg string) error {
	status := ExperimentStatusCompleted
	if errMsg != "" {
		status = ExperimentStatusFailed
		m = nil
	}

	var metrics []byte
	if m != nil {
		b, err := json.Marshal(m)
		if err != nil {
			return fmt.Errorf("failed to encode experiment metrics: %w", err)
		}
		metrics = b
	}

	var errVal *string
	if errMsg != "" {
		errVal = &errMsg
	}

	if _, err := s.pool.Exec(ctx, `
		UPDATE ai.experiments
		SET status = $2, metrics = $3, error_message = $4, finished_at = NOW()
		WHERE id = $1
	`, id, status, metrics, errVal); err != nil {
		return fmt.Errorf("failed to complete experiment: %w", err)
	}
	return nil
}

// RecordVerdict 把验证器链的裁决写回那一行实验（P2-9 接线）。与
// CompleteExperiment 分开：裁决不在 pipeline 里产生，时间上晚于 metrics 落库。
// 裁决写失败不回滚实验本身 —— 它是对已有结果的评论。
func (s *Store) RecordVerdict(ctx context.Context, id int64, verdict json.RawMessage) error {
	if id == 0 || len(verdict) == 0 {
		return nil
	}
	if _, err := s.pool.Exec(ctx,
		`UPDATE ai.experiments SET verdict = $2 WHERE id = $1`, id, verdict); err != nil {
		return fmt.Errorf("failed to record experiment verdict: %w", err)
	}
	return nil
}

// TrialStats 是一轮探索已落库的尝试计数（含失败）。
//
// 它是「试了多少次」的唯一真相源：进程重启后 loop 的 seq 归零，但这段计数
// 由 ai.experiments 的行派生，不会跟着丢。统计维的多重检验校正靠它。
type TrialStats struct {
	Total  int
	Failed int
}

// ExperimentTrialStats 读某一轮已落库的尝试数与其中失败数。
func (s *Store) ExperimentTrialStats(ctx context.Context, runID string) (TrialStats, error) {
	var st TrialStats
	err := s.pool.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE status = $2)
		FROM ai.experiments
		WHERE run_id = $1
	`, runID, ExperimentStatusFailed).Scan(&st.Total, &st.Failed)
	if err != nil {
		return TrialStats{}, fmt.Errorf("failed to count experiments of run %q: %w", runID, err)
	}
	return st, nil
}

// CountExperiments 返回 ai.experiments 的累计行数 —— 探索 / 回测 / 走查写过的
// 全部实验。读面 /api/pipeline/experiments/count 直接用它，不另立计数表。
func (s *Store) CountExperiments(ctx context.Context) (int64, error) {
	var n int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM ai.experiments`).Scan(&n); err != nil {
		return 0, fmt.Errorf("failed to count experiments: %w", err)
	}
	return n, nil
}

// ReapRunningExperimentsBefore 是启动期收尸：把 before 之前就已存在、且仍停在
// running 的实验行标记为 failed，并写上固定原因 ExperimentOrphanReason。
//
// 判据写死（AGENT-EXPLORE-STATE-REAP / D10=b）：
//   - 只看 status = 'running'；
//   - 只看 created_at < before（before 取本进程启动时刻）——启动时已经存在的
//     running 行不可能属于本进程，也不会有任何存活者去收尾它；
//   - 标 failed 而不是删除：失败行仍要留下「断在哪」的证据（实验日志的既有语义）；
//   - 幂等：同一批行收过一次就不再是 running，重复执行返回 0。
//
// 多副本共享同一库时，本方法会把别的副本正在跑的行也收掉；本仓按
// 「单写者」部署（ADR-027），多副本是另一个议题，不在这里兜底。
func (s *Store) ReapRunningExperimentsBefore(ctx context.Context, before time.Time, reason string) (int64, error) {
	if reason == "" {
		reason = ExperimentOrphanReason
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE ai.experiments
		SET status = $2, error_message = $3, finished_at = NOW()
		WHERE status = $1 AND created_at < $4
	`, ExperimentStatusRunning, ExperimentStatusFailed, reason, before)
	if err != nil {
		return 0, fmt.Errorf("failed to reap running experiments before %s: %w", before.UTC().Format(time.RFC3339), err)
	}
	return tag.RowsAffected(), nil
}

func marshalJSONBObject(m map[string]any) ([]byte, error) {
	if m == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(m)
}

func nullableString(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

// notFoundErr 供调用方区分「没记录」与「查询失败」；两个返回都为空时表示
// 没记录，调用方要如实上报，不要拿内置数据悄悄兜底。
var notFoundErr = pgx.ErrNoRows
