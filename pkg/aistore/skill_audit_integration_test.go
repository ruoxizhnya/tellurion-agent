package aistore

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestStore_RecordSkillRun_Integration 是真库腿（TEST_DATABASE_DSN 未设置则
// skip）：证明 V-40.P6 的审计行真的能落进 ai.skill_runs，并且「失败的调用
// 与产物不合 schema 的调用各有一行」不只是内存 fake 里的假象。
func TestStore_RecordSkillRun_Integration(t *testing.T) {
	store, closePool := connectTestStore(t)
	defer closePool()
	ctx := context.Background()

	const runID = "itest_skill_run"
	cleanup := func() {
		_, _ = store.pool.Exec(ctx, "DELETE FROM ai.skill_runs WHERE run_id=$1", runID)
	}
	cleanup()
	defer cleanup()

	startedAt := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

	require.NoError(t, store.RecordSkillRun(ctx, SkillRunRecord{
		SkillName:    "run_backtest",
		SkillVersion: "1.0.0",
		RunID:        runID,
		Fingerprint:  "fingerprint-ok",
		InputsDigest: "inputs-ok",
		OutputDigest: "output-ok",
		Tool:         "backtest.run",
		DataVersion:  "ds-2026-11-30",
		ModelVersion: "bt-2026.12",
		Outcome:      SkillOutcomeOK,
		DurationMS:   1200,
		StartedAt:    startedAt,
	}))
	require.NoError(t, store.RecordSkillRun(ctx, SkillRunRecord{
		SkillName:    "run_backtest",
		SkillVersion: "1.0.0",
		RunID:        runID,
		Fingerprint:  "fingerprint-output-invalid",
		InputsDigest: "inputs-bad",
		Tool:         "backtest.run",
		ModelVersion: "bt-2026.12",
		Outcome:      SkillOutcomeOutputInvalid,
		ErrorText:    "产物缺字段 total_trades",
		DurationMS:   800,
		StartedAt:    startedAt,
	}))

	rows, err := store.pool.Query(ctx, `
		SELECT skill_name, skill_version, fingerprint, inputs_digest, output_digest,
		       tool, data_version, model_version, outcome, error_text, duration_ms, started_at
		FROM ai.skill_runs
		WHERE run_id = $1
		ORDER BY id
	`, runID)
	require.NoError(t, err)
	defer rows.Close()

	type row struct {
		skillName    string
		skillVersion string
		fingerprint  string
		inputsDigest string
		outputDigest string
		tool         string
		dataVersion  string
		modelVersion string
		outcome      string
		errorText    string
		durationMS   int64
		startedAt    time.Time
	}
	var got []row
	for rows.Next() {
		var r row
		require.NoError(t, rows.Scan(&r.skillName, &r.skillVersion, &r.fingerprint, &r.inputsDigest,
			&r.outputDigest, &r.tool, &r.dataVersion, &r.modelVersion, &r.outcome, &r.errorText,
			&r.durationMS, &r.startedAt))
		got = append(got, r)
	}
	require.NoError(t, rows.Err())
	require.Len(t, got, 2, "成功与产物不合 schema 的调用都必须落库")

	assert.Equal(t, SkillOutcomeOK, got[0].outcome)
	assert.Equal(t, "backtest.run", got[0].tool)
	assert.Equal(t, "bt-2026.12", got[0].modelVersion)
	assert.Equal(t, "ds-2026-11-30", got[0].dataVersion)
	assert.Empty(t, got[0].errorText)
	assert.Equal(t, int64(1200), got[0].durationMS)
	assert.True(t, got[0].startedAt.Equal(startedAt), "started_at 必须按调用方给的时刻落库")

	assert.Equal(t, SkillOutcomeOutputInvalid, got[1].outcome)
	assert.Contains(t, got[1].errorText, "total_trades")
	assert.Empty(t, got[1].outputDigest, "没有产物就不伪造产物摘要")
}
