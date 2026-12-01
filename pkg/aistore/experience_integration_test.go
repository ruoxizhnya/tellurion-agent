package aistore

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	kitdb "github.com/ruoxizhnya/tellurion-kit/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-agent/pkg/ai/memory"
)

// connectExperiencePool 开一条**独立连接池**并跑幂等迁移。
//
// 它就是「重启」腿：新池 = 新连接 = 进程内没有任何记忆缓存，召回只能来自
// ai.experience / ai.experience_decisions 两行数据。
func connectExperiencePool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if strings.TrimSpace(dsn) == "" {
		t.Skip("TEST_DATABASE_DSN 未设置：跳过真库腿（本地 docker compose 起库后指定 DSN 可跑）")
	}
	pool, err := kitdb.Connect(context.Background(), dsn, kitdb.DefaultPoolOptions())
	require.NoError(t, err)
	require.NoError(t, Migrate(context.Background(), pool))
	return pool
}

// TestExperienceStore_SurvivesRestart 是 V-41 P4/P5 持久化腿的判据：
// 写入 → 关闭连接池（重启）→ 新连接召回，过期、矛盾、归因三件事都仍成立。
//
// 为什么必须换池：同一个 Store 里召回，只能证明内存里的 map 没丢。持久化的
// 语义是「进程没了，事实还在」，所以读侧必须来自一条全新的连接。
func TestExperienceStore_SurvivesRestart(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	past := now.Add(-48 * time.Hour)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	claimKey := "itest-v41|" + suffix // 与真库既有行隔离，跑完即删
	decisionID := "itest-v41#" + suffix
	runID := "itest-v41-" + suffix

	// ---- 第一个连接池：写 ----
	pool1 := connectExperiencePool(t)
	store1 := NewExperienceStore(pool1)

	okID, err := store1.Put(ctx, memory.Entry{
		ClaimKey: claimKey, Regime: "trend",
		Outcome: memory.OutcomeSuccess, Explanation: "训练期 IC 稳定",
		Provenance: memory.Provenance{
			Source: "experiment", RefID: suffix + "-1", RunID: runID,
			At: now.Add(-time.Hour),
		},
		RecordedAt: now.Add(-time.Hour),
	})
	require.NoError(t, err)
	require.NotEmpty(t, okID)

	failID, err := store1.Put(ctx, memory.Entry{
		ClaimKey: claimKey, Regime: "trend",
		Outcome: memory.OutcomeFailure, Explanation: "OOS 段失效，回撤超限",
		Provenance: memory.Provenance{
			Source: "experiment", RefID: suffix + "-2", RunID: runID,
			At: now.Add(-30 * time.Minute),
		},
		RecordedAt: now.Add(-30 * time.Minute),
	})
	require.NoError(t, err)

	// 过期条目与可用条目同 ClaimKey：它必须进 Expired，且**不**参与矛盾判定。
	expiredID, err := store1.Put(ctx, memory.Entry{
		ClaimKey: claimKey, Regime: "old-regime",
		Outcome: memory.OutcomeSuccess, Explanation: "旧制度下的结论，已过期",
		Provenance: memory.Provenance{
			Source: "backtest", RefID: suffix + "-3", At: past,
		},
		RecordedAt: past, ValidUntil: &past,
	})
	require.NoError(t, err)

	// 准入规则在持久化路径上同样生效：缺 provenance / claim_key / 解释一律拒。
	_, err = store1.Put(ctx, memory.Entry{
		ClaimKey: claimKey, Outcome: memory.OutcomeSuccess, Explanation: "没有来源",
	})
	assert.ErrorIs(t, err, memory.ErrMissingProvenance)

	_, err = store1.Put(ctx, memory.Entry{
		Outcome: memory.OutcomeSuccess, Explanation: "没有 claim_key",
		Provenance: memory.Provenance{Source: "experiment", RefID: suffix + "-4", At: now},
	})
	assert.ErrorIs(t, err, memory.ErrMissingClaimKey)

	_, err = store1.Put(ctx, memory.Entry{
		ClaimKey: claimKey, Outcome: memory.OutcomeSuccess,
		Provenance: memory.Provenance{Source: "experiment", RefID: suffix + "-5", At: now},
	})
	assert.ErrorIs(t, err, memory.ErrMissingExplanation)

	// 归因：决策引用两条可用记忆；引用不存在的 ID / 改写归属都必须拒。
	require.NoError(t, store1.RecordDecision(ctx, memory.Decision{
		ID: decisionID, RunID: runID, Seq: 1,
		EntryIDs: []string{okID, failID},
		Summary:  "在记忆提示的邻域内采样",
		At:       now,
	}))
	err = store1.RecordDecision(ctx, memory.Decision{
		ID: decisionID + "-ghost", EntryIDs: []string{"mem-does-not-exist"},
	})
	assert.ErrorIs(t, err, memory.ErrUnknownMemory)
	err = store1.RecordDecision(ctx, memory.Decision{
		ID: decisionID, EntryIDs: []string{okID},
	})
	assert.ErrorIs(t, err, memory.ErrDecisionConflict)
	pool1.Close()

	// ---- 第二个连接池：重启后读 ----
	pool2 := connectExperiencePool(t)
	defer pool2.Close()
	defer func() {
		ctx := context.Background()
		_, _ = pool2.Exec(ctx, `DELETE FROM ai.experience_decisions WHERE decision_id = $1`, decisionID)
		_, _ = pool2.Exec(ctx, `DELETE FROM ai.experience WHERE claim_key = $1`, claimKey)
	}()
	store2 := NewExperienceStore(pool2)

	res, err := store2.Recall(ctx, memory.Query{ClaimKey: claimKey, Now: now})
	require.NoError(t, err)

	require.Len(t, res.Entries, 2, "重启后可用的两条必须都能召回")
	assert.Equal(t, failID, res.Entries[0].ID, "按记录时间倒序：较新的失败经验在前")
	assert.Equal(t, okID, res.Entries[1].ID)
	assert.Equal(t, claimKey, res.Entries[0].ClaimKey)

	require.Len(t, res.Expired, 1, "过期条目要从库里读出来并进 Expired，不能静默消失")
	assert.Equal(t, expiredID, res.Expired[0].ID)

	require.Len(t, res.Conflicts, 1, "同一 ClaimKey 下成功与失败并存必须报矛盾")
	assert.Equal(t, claimKey, res.Conflicts[0].ClaimKey)
	require.Len(t, res.Conflicts[0].Entries, 2, "矛盾只数可用条目：过期那条不参与")
	assert.Contains(t, res.Conflicts[0].Reason, "不得静默取最新")

	// 归因在重启后仍双向可查。
	decisions, err := store2.DecisionsFor(ctx, okID)
	require.NoError(t, err)
	require.Len(t, decisions, 1)
	assert.Equal(t, decisionID, decisions[0].ID)
	assert.Equal(t, runID, decisions[0].RunID)

	entries, err := store2.EntriesFor(ctx, decisionID)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, okID, entries[0].ID, "按决策记录里的引用顺序返回")
	assert.Equal(t, failID, entries[1].ID)

	_, err = store2.EntriesFor(ctx, decisionID+"-nope")
	assert.ErrorIs(t, err, memory.ErrUnknownMemory)
}
