package aistore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"tellurion-agent/pkg/ai/memory"
)

// ExperienceStore 是 `ai.experience`（记忆条目）与 `ai.experience_decisions`
// （决策 → 记忆引用的归属）的持久化实现。
//
// 它**不重写规则**：准入（provenance / claim_key / 解释）、ID 派生、矛盾检出
// 全部调用 `pkg/ai/memory` 的同一套函数。持久化的价值是跨重启可查，不是
// 「换一种解释」——两份规则一定会漂移，漂移的方向通常是「库里宽松、内存严格」，
// 于是同一件事在重启前后得到不同答案。
//
// 三条与内存实现一致的口径：
//   - 过期条目**不删除**：召回时进 `Expired`（「当时为什么这么判」仍可追），
//     但不再进 `Entries`，也不参与矛盾判定；
//   - 矛盾按 `ClaimKey` 分组报出，双方条目都返回 —— 不按 recorded_at 取最新；
//   - 归因引用必须真实存在：允许引用不存在的 ID 等于允许伪造归因。
type ExperienceStore struct {
	pool *pgxpool.Pool
}

// NewExperienceStore 用现成连接池构造（池的生命周期由调用方管）。
func NewExperienceStore(pool *pgxpool.Pool) *ExperienceStore {
	return &ExperienceStore{pool: pool}
}

// experienceColumns 是读面列序，与 scanExperience 一一对应。
const experienceColumns = `id, claim_key, regime, outcome, explanation,
	prov_source, prov_ref_id, prov_run_id, prov_at, prov_note,
	recorded_at, valid_until`

// Put 写入一条经验。缺 provenance / claim_key / 解释一律拒绝（与内存实现同口径）。
//
// 重复写入同一 ID 会覆盖解释与有效期：ID 由「哪次产物的什么结局」派生，
// 同一件事的补充说明应当落在同一行上，而不是堆出两条看起来像两次观测的记录。
func (s *ExperienceStore) Put(ctx context.Context, e memory.Entry) (string, error) {
	if err := memory.ValidateEntry(e); err != nil {
		return "", err
	}
	if e.RecordedAt.IsZero() {
		e.RecordedAt = time.Now().UTC()
	}
	if e.ID == "" {
		e.ID = memory.EntryID(e)
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO ai.experience (
			id, claim_key, regime, outcome, explanation,
			prov_source, prov_ref_id, prov_run_id, prov_at, prov_note,
			recorded_at, valid_until
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		ON CONFLICT (id) DO UPDATE SET
			claim_key = EXCLUDED.claim_key,
			regime = EXCLUDED.regime,
			outcome = EXCLUDED.outcome,
			explanation = EXCLUDED.explanation,
			recorded_at = EXCLUDED.recorded_at,
			valid_until = EXCLUDED.valid_until`,
		e.ID, e.ClaimKey, e.Regime, string(e.Outcome), e.Explanation,
		e.Provenance.Source, e.Provenance.RefID, e.Provenance.RunID,
		e.Provenance.At, e.Provenance.Note,
		e.RecordedAt, e.ValidUntil,
	)
	if err != nil {
		return "", fmt.Errorf("aistore: 写入经验条目失败: %w", err)
	}
	return e.ID, nil
}

// Recall 按条件召回：过期进 Expired、矛盾进 Conflicts、可用条目按时间倒序。
//
// 必须在 Go 侧拆分过期/可用，而不是在 SQL 里 WHERE valid_until IS NULL ——
// 后者会让「过期被排除」这件事在结果里彻底消失，调用方看到的就只是一次
// 条数变少的召回（那正是 AD 要消灭的静默）。
func (s *ExperienceStore) Recall(ctx context.Context, q memory.Query) (memory.RecallResult, error) {
	now := q.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+experienceColumns+`
		FROM ai.experience
		WHERE ($1 = '' OR regime = $1) AND ($2 = '' OR claim_key = $2)
		ORDER BY recorded_at DESC, id`, q.Regime, q.ClaimKey)
	if err != nil {
		return memory.RecallResult{}, fmt.Errorf("aistore: 召回经验失败: %w", err)
	}
	defer rows.Close()

	var out memory.RecallResult
	alive := make([]memory.Entry, 0, 8)
	for rows.Next() {
		e, err := scanExperience(rows)
		if err != nil {
			return memory.RecallResult{}, err
		}
		if e.Expired(now) {
			out.Expired = append(out.Expired, e)
			continue
		}
		alive = append(alive, e)
	}
	if err := rows.Err(); err != nil {
		return memory.RecallResult{}, fmt.Errorf("aistore: 读经验行失败: %w", err)
	}
	out.Conflicts = memory.DetectConflicts(alive)
	out.Entries = alive
	if q.Limit > 0 && len(out.Entries) > q.Limit {
		out.Entries = out.Entries[:q.Limit]
	}
	return out, nil
}

// Conflicts 返回全库当前的矛盾分组（不含已过期条目）。
func (s *ExperienceStore) Conflicts(ctx context.Context, now time.Time) ([]memory.Conflict, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	rows, err := s.pool.Query(ctx, `SELECT `+experienceColumns+` FROM ai.experience ORDER BY claim_key, recorded_at DESC, id`)
	if err != nil {
		return nil, fmt.Errorf("aistore: 读经验失败: %w", err)
	}
	defer rows.Close()

	alive := make([]memory.Entry, 0, 16)
	for rows.Next() {
		e, err := scanExperience(rows)
		if err != nil {
			return nil, err
		}
		if e.Expired(now) {
			continue
		}
		alive = append(alive, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("aistore: 读经验行失败: %w", err)
	}
	return memory.DetectConflicts(alive), nil
}

// RecordDecision 记录「哪条/些记忆影响了哪个决策」。
//
// 引用的条目必须真实存在；同一决策 ID 的归属集合不可改写（决策账本不是
// 可回写的日志）。两条都是先查后写，且在同一事务里 —— 分开做就会出现
// 「查的时候在、写的时候没了」的空窗。
func (s *ExperienceStore) RecordDecision(ctx context.Context, d memory.Decision) error {
	if err := memory.ValidateDecision(d); err != nil {
		return err
	}
	if d.At.IsZero() {
		d.At = time.Now().UTC()
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("aistore: 开启归因事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `SELECT id FROM ai.experience WHERE id = ANY($1)`, d.EntryIDs)
	if err != nil {
		return fmt.Errorf("aistore: 校验记忆引用失败: %w", err)
	}
	found := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("aistore: 读记忆引用失败: %w", err)
		}
		found[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("aistore: 读记忆引用失败: %w", err)
	}
	for _, id := range d.EntryIDs {
		if !found[id] {
			return fmt.Errorf("%w: %q", memory.ErrUnknownMemory, id)
		}
	}

	var prev []string
	err = tx.QueryRow(ctx, `SELECT entry_ids FROM ai.experience_decisions WHERE decision_id = $1`, d.ID).Scan(&prev)
	switch {
	case err == nil:
		if !memory.SameIDs(prev, d.EntryIDs) {
			return fmt.Errorf("%w: 决策 %q 已记录为 %v，本次为 %v",
				memory.ErrDecisionConflict, d.ID, prev, d.EntryIDs)
		}
	case errors.Is(err, pgx.ErrNoRows):
		if _, err := tx.Exec(ctx, `
			INSERT INTO ai.experience_decisions (decision_id, run_id, seq, summary, entry_ids, created_at)
			VALUES ($1,$2,$3,$4,$5,$6)`,
			d.ID, d.RunID, d.Seq, d.Summary, d.EntryIDs, d.At,
		); err != nil {
			return fmt.Errorf("aistore: 写入决策归因失败: %w", err)
		}
	default:
		return fmt.Errorf("aistore: 读决策归因失败: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("aistore: 提交归因事务失败: %w", err)
	}
	return nil
}

// DecisionsFor 回答「这条记忆影响了哪些决策」。
func (s *ExperienceStore) DecisionsFor(ctx context.Context, entryID string) ([]memory.Decision, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT decision_id, run_id, seq, summary, entry_ids, created_at
		FROM ai.experience_decisions
		WHERE entry_ids @> ARRAY[$1]::text[]
		ORDER BY decision_id`, entryID)
	if err != nil {
		return nil, fmt.Errorf("aistore: 反查决策失败: %w", err)
	}
	defer rows.Close()

	var out []memory.Decision
	for rows.Next() {
		var d memory.Decision
		if err := rows.Scan(&d.ID, &d.RunID, &d.Seq, &d.Summary, &d.EntryIDs, &d.At); err != nil {
			return nil, fmt.Errorf("aistore: 读决策行失败: %w", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("aistore: 读决策行失败: %w", err)
	}
	return out, nil
}

// EntriesFor 回答「这条决策用了哪些记忆」。
//
// 顺序按决策记录里的引用顺序返回，便于回放「当时先看的是哪条」。
func (s *ExperienceStore) EntriesFor(ctx context.Context, decisionID string) ([]memory.Entry, error) {
	var ids []string
	err := s.pool.QueryRow(ctx,
		`SELECT entry_ids FROM ai.experience_decisions WHERE decision_id = $1`, decisionID).Scan(&ids)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: 决策 %q", memory.ErrUnknownMemory, decisionID)
	}
	if err != nil {
		return nil, fmt.Errorf("aistore: 读决策归因失败: %w", err)
	}

	rows, err := s.pool.Query(ctx, `SELECT `+experienceColumns+` FROM ai.experience WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, fmt.Errorf("aistore: 读经验失败: %w", err)
	}
	defer rows.Close()

	byID := make(map[string]memory.Entry, len(ids))
	for rows.Next() {
		e, err := scanExperience(rows)
		if err != nil {
			return nil, err
		}
		byID[e.ID] = e
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("aistore: 读经验行失败: %w", err)
	}

	out := make([]memory.Entry, 0, len(ids))
	for _, id := range ids {
		e, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("%w: 决策 %q 引用的记忆 %q 不存在", memory.ErrUnknownMemory, decisionID, id)
		}
		out = append(out, e)
	}
	return out, nil
}

// scanExperience 读一行经验；列序必须与 experienceColumns 一致。
func scanExperience(rows pgx.Rows) (memory.Entry, error) {
	var (
		e       memory.Entry
		outcome string
	)
	if err := rows.Scan(
		&e.ID, &e.ClaimKey, &e.Regime, &outcome, &e.Explanation,
		&e.Provenance.Source, &e.Provenance.RefID, &e.Provenance.RunID,
		&e.Provenance.At, &e.Provenance.Note,
		&e.RecordedAt, &e.ValidUntil,
	); err != nil {
		return memory.Entry{}, fmt.Errorf("aistore: 读经验行失败: %w", err)
	}
	e.Outcome = memory.Outcome(strings.TrimSpace(outcome))
	return e, nil
}
