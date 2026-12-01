package memory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fixtureProvenance() Provenance {
	return Provenance{
		Source: "experiment", RefID: "exp-42", RunID: "run-1",
		At: time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC),
	}
}

// TestExperienceStore 钉 E-V41-3：没有 provenance 不入库；过期与矛盾要报出来；
// 每条记忆能回答「影响了哪个决策」。
func TestExperienceStore(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	ctx := context.Background()

	t.Run("没有 provenance 不入库", func(t *testing.T) {
		s := NewStore()
		cases := []Provenance{
			{},                     // 全空
			{Source: "experiment"}, // 缺 ref_id
			{RefID: "exp-1"},       // 缺 source
		}
		for _, p := range cases {
			_, err := s.Put(ctx, Entry{
				ClaimKey: "momentum|lookback=20", Outcome: OutcomeSuccess,
				Explanation: "训练期 Sharpe 1.4", Provenance: p, RecordedAt: now,
			})
			require.Error(t, err, "provenance=%+v 应被拒", p)
			assert.True(t, errors.Is(err, ErrMissingProvenance), "拒绝理由要点名 provenance：%v", err)
		}
		res, err := s.Recall(ctx, Query{Now: now})
		require.NoError(t, err)
		assert.Empty(t, res.Entries, "被拒的条目不能半截入库")
	})

	t.Run("成功与失败经验都可落库并带解释", func(t *testing.T) {
		s := NewStore().WithClock(func() time.Time { return now })
		idOK, err := s.Put(ctx, Entry{
			ClaimKey: "momentum|lookback=20", Regime: "trend",
			Outcome: OutcomeSuccess, Explanation: "窗口内 IC 稳定",
			Provenance: fixtureProvenance(),
		})
		require.NoError(t, err)
		require.NotEmpty(t, idOK)

		_, err = s.Put(ctx, Entry{
			ClaimKey: "meanrev|zscore=2", Regime: "range",
			Outcome: OutcomeFailure, Explanation: "震荡市被反复止损",
			Provenance: Provenance{Source: "backtest", RefID: "bt-9", At: now},
		})
		require.NoError(t, err)

		res, err := s.Recall(ctx, Query{Regime: "trend", Now: now})
		require.NoError(t, err)
		require.Len(t, res.Entries, 1)
		assert.Equal(t, OutcomeSuccess, res.Entries[0].Outcome)
		assert.Equal(t, "窗口内 IC 稳定", res.Entries[0].Explanation)
		assert.Equal(t, "exp-42", res.Entries[0].Provenance.RefID, "召回必须带回 provenance，否则没法复核")
		assert.Equal(t, now, res.Entries[0].RecordedAt, "零值记录时间由存储时钟补")
		assert.Empty(t, res.Conflicts)
	})

	t.Run("缺解释与缺 claim_key 也拒绝", func(t *testing.T) {
		s := NewStore()
		_, err := s.Put(ctx, Entry{ClaimKey: "k", Outcome: OutcomeSuccess, Provenance: fixtureProvenance()})
		assert.True(t, errors.Is(err, ErrMissingExplanation))

		_, err = s.Put(ctx, Entry{Outcome: OutcomeSuccess, Explanation: "x", Provenance: fixtureProvenance()})
		assert.True(t, errors.Is(err, ErrMissingClaimKey))
	})

	t.Run("过期条目被排除并如实报出", func(t *testing.T) {
		s := NewStore()
		past := now.Add(-48 * time.Hour)
		_, err := s.Put(ctx, Entry{
			ClaimKey: "momentum|lookback=20", Outcome: OutcomeSuccess,
			Explanation: "旧制度下的结论", Provenance: fixtureProvenance(),
			ValidUntil: &past,
		})
		require.NoError(t, err)

		res, err := s.Recall(ctx, Query{Now: now})
		require.NoError(t, err)
		assert.Empty(t, res.Entries, "过期条目不得参与召回")
		require.Len(t, res.Expired, 1, "过期必须报出来，不能静默丢掉")
		assert.Equal(t, "旧制度下的结论", res.Expired[0].Explanation)
	})

	t.Run("互相矛盾不得静默取最新", func(t *testing.T) {
		s := NewStore()
		_, err := s.Put(ctx, Entry{
			ClaimKey: "momentum|lookback=20", Outcome: OutcomeSuccess,
			Explanation: "第一批次样本内成立", Provenance: Provenance{Source: "experiment", RefID: "exp-1", At: now.Add(-24 * time.Hour)},
			RecordedAt: now.Add(-24 * time.Hour),
		})
		require.NoError(t, err)
		_, err = s.Put(ctx, Entry{
			ClaimKey: "momentum|lookback=20", Outcome: OutcomeFailure,
			Explanation: "OOS 段失效", Provenance: Provenance{Source: "experiment", RefID: "exp-2", At: now},
			RecordedAt: now,
		})
		require.NoError(t, err)

		res, err := s.Recall(ctx, Query{ClaimKey: "momentum|lookback=20", Now: now})
		require.NoError(t, err)
		require.Len(t, res.Entries, 2, "矛盾的两条都要返回，不能只留最新那条")
		require.Len(t, res.Conflicts, 1)
		assert.Equal(t, "momentum|lookback=20", res.Conflicts[0].ClaimKey)
		assert.Len(t, res.Conflicts[0].Entries, 2)
		assert.Contains(t, res.Conflicts[0].Reason, "不得静默取最新")

		// 两条都没有 ValidUntil，不会自行过期：冲突在 72 小时后仍然成立。
		all, err := s.Conflicts(ctx, now.Add(72*time.Hour))
		require.NoError(t, err)
		assert.Len(t, all, 1)
	})

	t.Run("归因双向可查", func(t *testing.T) {
		s := NewStore()
		id, err := s.Put(ctx, Entry{
			ClaimKey: "momentum|lookback=20", Outcome: OutcomeSuccess,
			Explanation: "样本内成立", Provenance: fixtureProvenance(), RecordedAt: now,
		})
		require.NoError(t, err)

		require.NoError(t, s.RecordDecision(ctx, Decision{
			ID: "run-1#3", RunID: "run-1", Seq: 3,
			EntryIDs: []string{id}, Summary: "在记忆提示的邻域内采样",
		}))

		decisions, err := s.DecisionsFor(ctx, id)
		require.NoError(t, err)
		require.Len(t, decisions, 1)
		assert.Equal(t, "run-1#3", decisions[0].ID)

		entries, err := s.EntriesFor(ctx, "run-1#3")
		require.NoError(t, err)
		require.Len(t, entries, 1)
		assert.Equal(t, id, entries[0].ID)

		_, err = s.EntriesFor(ctx, "run-1#99")
		assert.True(t, errors.Is(err, ErrUnknownMemory), "查不到的决策不能返回空而不报")
	})

	t.Run("不能引用不存在的记忆，也不能空引用", func(t *testing.T) {
		s := NewStore()
		err := s.RecordDecision(ctx, Decision{ID: "d-1", EntryIDs: []string{"mem-ghost"}})
		assert.True(t, errors.Is(err, ErrUnknownMemory))

		err = s.RecordDecision(ctx, Decision{ID: "d-2"})
		assert.True(t, errors.Is(err, ErrEmptyDecision))

		id, err := s.Put(ctx, Entry{
			ClaimKey: "k", Outcome: OutcomeFailure, Explanation: "x",
			Provenance: fixtureProvenance(), RecordedAt: now,
		})
		require.NoError(t, err)
		require.NoError(t, s.RecordDecision(ctx, Decision{ID: "d-3", EntryIDs: []string{id}}))
		err = s.RecordDecision(ctx, Decision{ID: "d-3", EntryIDs: []string{id, id}})
		assert.True(t, errors.Is(err, ErrDecisionConflict), "同一决策改归属等于篡改账本")
	})
}
