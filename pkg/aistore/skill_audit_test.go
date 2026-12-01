package aistore

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSkillAudit 是 V-40.P6 / E-V40-4 的库侧口径腿（不需要真库）：
// outcome 词表闭合、缺坐标写不进去、枚举外取值在写库前被拒。
func TestSkillAudit(t *testing.T) {
	t.Run("outcome 枚举闭合", func(t *testing.T) {
		for _, outcome := range []string{
			SkillOutcomeOK,
			SkillOutcomeError,
			SkillOutcomeRejected,
			SkillOutcomeSpecInvalid,
			SkillOutcomeOutputInvalid,
		} {
			assert.True(t, ValidSkillOutcome(outcome), "%s 应在枚举内", outcome)
		}
		for _, bogus := range []string{"", "OK", "ok ", "denied"} {
			assert.False(t, ValidSkillOutcome(bogus), "%q 不在枚举内", bogus)
		}
	})

	t.Run("缺技能名/运行坐标 ⇒ 写库前拒绝", func(t *testing.T) {
		store := &Store{}
		err := store.RecordSkillRun(context.Background(), SkillRunRecord{
			RunID:   "run-1",
			Outcome: SkillOutcomeOK,
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "skill_name")

		err = store.RecordSkillRun(context.Background(), SkillRunRecord{
			SkillName: "run_backtest",
			Outcome:   SkillOutcomeOK,
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "run_id")
	})

	t.Run("枚举外 outcome ⇒ 点名取值", func(t *testing.T) {
		store := &Store{}
		err := store.RecordSkillRun(context.Background(), SkillRunRecord{
			SkillName: "run_backtest",
			RunID:     "run-1",
			Outcome:   "bogus",
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "bogus")
	})
}

// TestSkillAuditTable_Declared 钉住 DDL 与列清单：审计口径里点名的六类
// 坐标（输入/输出/工具/数据版本/模型版本/指纹）必须在库里各有一列。
func TestSkillAuditTable_Declared(t *testing.T) {
	cols := aiTableColumns(t, "ai.skill_runs")
	for _, want := range []string{
		"run_id", "skill_name", "skill_version", "fingerprint",
		"inputs_digest", "output_digest", "tool", "data_version",
		"model_version", "outcome", "error_text", "duration_ms", "started_at",
	} {
		assert.True(t, cols[want], "ai.skill_runs 缺列 %s", want)
	}
	if _, ok := agentOwnedTables["ai.skill_runs"]; !ok {
		t.Errorf("ai.skill_runs 是本仓自持表，必须登记进 agentOwnedTables（否则清单核对会漏）")
	}
	if !strings.Contains(agentOwnedTables["ai.skill_runs"], "V-40") {
		t.Errorf("ai.skill_runs 的自持理由应点名设计点（V-40.P6 / E-V40-4）")
	}
}
