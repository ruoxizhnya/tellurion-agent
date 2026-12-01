package loop

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai/memory"
)

// failingRecall 模拟经验库读面故障（降级路径，E-V41-3 / I-V41.P5）。
type failingRecall struct{}

func (failingRecall) Recall(context.Context, memory.Query) (memory.RecallResult, error) {
	return memory.RecallResult{}, errors.New("经验库不可达")
}

// brokenAttribution 模拟归因账本写不进去。
type brokenAttribution struct{}

func (brokenAttribution) RecordDecision(context.Context, memory.Decision) error {
	return errors.New("归因账本写失败")
}

// TestMemoryInLoop 钉 E-V41-3 的跨轮次半边（I-V41.P5）：
// 经验进入提议与假设、归属可反查、读不到时降级而不是阻塞。
func TestMemoryInLoop(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

	seed := func(t *testing.T) (*memory.Store, string) {
		t.Helper()
		s := memory.NewStore()
		id, err := s.Put(ctx, memory.Entry{
			ClaimKey: "momentum|lookback=20", Regime: "trend",
			Outcome: memory.OutcomeSuccess, Explanation: "训练期 IC 稳定，OOS 未塌",
			Provenance: memory.Provenance{Source: "experiment", RefID: "exp-7", RunID: "run-old", At: now},
			RecordedAt: now,
		})
		require.NoError(t, err)
		return s, id
	}

	t.Run("经验进入建议、假设与归因账本", func(t *testing.T) {
		store, id := seed(t)
		prop := NewMemoryProposer(ctx, &scriptedProposer{}, store, "trend").
			WithClock(func() time.Time { return now })
		ctrl := NewController(&fakeTryRunner{}, prop, nil).WithMemory(store)

		out, err := ctrl.Run(ctx, Config{RunID: "run-mem", Description: "动量策略", MaxTries: 2})
		require.NoError(t, err)
		require.Len(t, out.Tries, 2)
		for _, a := range out.Tries {
			assert.Equal(t, []string{id}, a.MemoryRefs, "用到的经验必须随尝试留下坐标")
			assert.Contains(t, a.Hypothesis, "记忆", "记忆影响过假设就要在假设里看得见")
			assert.Contains(t, a.Hypothesis, "训练期 IC 稳定")
		}

		decisions, err := store.DecisionsFor(ctx, id)
		require.NoError(t, err)
		require.Len(t, decisions, 2, "哪条记忆影响了哪些决策，必须可反查")
		assert.Equal(t, "run-mem#0", decisions[0].ID)
		assert.Equal(t, "run-mem#1", decisions[1].ID)

		entries, err := store.EntriesFor(ctx, "run-mem#1")
		require.NoError(t, err)
		require.Len(t, entries, 1)
		assert.Equal(t, id, entries[0].ID)
	})

	t.Run("读不到经验降级为无记忆", func(t *testing.T) {
		store := memory.NewStore()
		prop := NewMemoryProposer(ctx, &scriptedProposer{}, failingRecall{}, "trend")
		ctrl := NewController(&fakeTryRunner{}, prop, nil).WithMemory(store)

		out, err := ctrl.Run(ctx, Config{RunID: "run-degraded", Description: "动量策略", MaxTries: 2})
		require.NoError(t, err, "经验库是增益不是依赖，读不到不该让探索失败")
		require.Len(t, out.Tries, 2)
		for _, a := range out.Tries {
			assert.Empty(t, a.MemoryRefs)
			assert.Contains(t, a.Hypothesis, "降级为无记忆", "降级必须留痕，否则事后分不清「没用上」和「读不到」")
		}
	})

	t.Run("没有任何可用经验时写明", func(t *testing.T) {
		store := memory.NewStore()
		prop := NewMemoryProposer(ctx, &scriptedProposer{}, store, "trend")
		out, err := NewController(&fakeTryRunner{}, prop, nil).Run(ctx,
			Config{RunID: "run-empty", Description: "动量策略", MaxTries: 1})
		require.NoError(t, err)
		require.Len(t, out.Tries, 1)
		assert.Empty(t, out.Tries[0].MemoryRefs)
		assert.Contains(t, out.Tries[0].Hypothesis, "没有可用经验")
	})

	t.Run("矛盾经验同时带出并点名", func(t *testing.T) {
		store, _ := seed(t)
		_, err := store.Put(ctx, memory.Entry{
			ClaimKey: "momentum|lookback=20", Regime: "trend",
			Outcome: memory.OutcomeFailure, Explanation: "OOS 段失效，回撤超限",
			Provenance: memory.Provenance{Source: "experiment", RefID: "exp-8", At: now},
			RecordedAt: now.Add(time.Hour),
		})
		require.NoError(t, err)

		prop := NewMemoryProposer(ctx, &scriptedProposer{}, store, "trend").
			WithClock(func() time.Time { return now.Add(2 * time.Hour) })
		out, err := NewController(&fakeTryRunner{}, prop, nil).Run(ctx,
			Config{RunID: "run-conflict", Description: "动量策略", MaxTries: 1})
		require.NoError(t, err)
		require.Len(t, out.Tries, 1)
		assert.Len(t, out.Tries[0].MemoryRefs, 2, "矛盾的两条都要带出，不能只留最新那条")
		assert.Contains(t, out.Tries[0].Hypothesis, "互相矛盾")
		assert.Contains(t, out.Tries[0].Hypothesis, "不得单取最新")
	})

	t.Run("归因写不进去就不开跑", func(t *testing.T) {
		store, _ := seed(t)
		prop := NewMemoryProposer(ctx, &scriptedProposer{}, store, "trend").
			WithClock(func() time.Time { return now })
		runner := &fakeTryRunner{}
		ctrl := NewController(runner, prop, nil).WithMemory(brokenAttribution{})

		_, err := ctrl.Run(ctx, Config{RunID: "run-broken", Description: "动量策略", MaxTries: 2})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "归因")
		assert.Empty(t, runner.calls, "用了记忆却不留归属，不允许继续跑")
	})
}
