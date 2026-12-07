package aistore

import (
	"context"
	"encoding/json"
	"fmt"
)

// ExperimentResearchContext 是一次尝试**落库的研究坐标读面**（V3.0 M0）。
//
// 这一层只做存取，不做判定：`Raw` 是 `params->'research_context'` 的原样 JSONB，
// `Present` 是「这一行到底有没有这个键」。两者必须分开 —— 「没有坐标」是
// legacy/unfrozen 的合法形态，「有坐标但读不懂」是账本漂移，读面不能把后者
// 悄悄当成前者。判定在 `pkg/ai/research.Consume`（走契约严格解码）。
type ExperimentResearchContext struct {
	ExperimentID int64
	Seq          int
	Status       string
	// Present 表示 params 里存在 research_context 键。
	Present bool
	// Raw 是该键的原样 JSON（Present=false 时为 nil）。
	Raw json.RawMessage
}

// ListResearchContexts 读某一轮已落库的每次尝试的研究坐标，按 seq 升序。
//
// 读失败必须报错：这一层不做「读不到就当没有坐标」的降级 —— 那会把账本故障
// 伪装成 legacy/unfrozen，正是 M0 出口 #4 要防的事。
func (s *Store) ListResearchContexts(ctx context.Context, runID string) ([]ExperimentResearchContext, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, seq, status,
		       (params ? 'research_context') AS present,
		       params->'research_context'
		FROM ai.experiments
		WHERE run_id = $1
		ORDER BY seq
	`, runID)
	if err != nil {
		return nil, fmt.Errorf("failed to read research contexts of run %q: %w", runID, err)
	}
	defer rows.Close()

	var out []ExperimentResearchContext
	for rows.Next() {
		var (
			item    ExperimentResearchContext
			raw     []byte
			present bool
		)
		if err := rows.Scan(&item.ExperimentID, &item.Seq, &item.Status, &present, &raw); err != nil {
			return nil, fmt.Errorf("failed to scan research context row of run %q: %w", runID, err)
		}
		item.Present = present
		if present && len(raw) > 0 {
			item.Raw = json.RawMessage(raw)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate research contexts of run %q: %w", runID, err)
	}
	return out, nil
}
