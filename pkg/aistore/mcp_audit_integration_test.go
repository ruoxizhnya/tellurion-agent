package aistore

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestStore_RecordMCPToolCall_Integration 是真库腿（TEST_DATABASE_DSN 未设置
// 则 skip）：证明 V-39.P5 的审计行真的能落进 ai.mcp_tool_calls，并且「失败
// 的那条也落库」不只是内存 fake 里的假象。
func TestStore_RecordMCPToolCall_Integration(t *testing.T) {
	store, closePool := connectTestStore(t)
	defer closePool()
	ctx := context.Background()

	const capability = "itest_mcp_audit"
	cleanup := func() {
		_, _ = store.pool.Exec(ctx, "DELETE FROM ai.mcp_tool_calls WHERE capability=$1", capability)
	}
	cleanup()
	defer cleanup()

	calledAt := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	digest := strings.Repeat("a", 64)

	require.NoError(t, store.RecordMCPToolCall(ctx, MCPToolCall{
		Capability: capability,
		Tool:       "data.ohlcv",
		ArgsDigest: digest,
		Outcome:    MCPOutcomeOK,
		DurationMS: 12,
		CalledAt:   calledAt,
	}))
	require.NoError(t, store.RecordMCPToolCall(ctx, MCPToolCall{
		Capability: capability,
		Tool:       "factor.compute",
		ArgsDigest: digest,
		Outcome:    MCPOutcomeError,
		ErrorText:  "downstream timeout",
		DurationMS: 3,
		CalledAt:   calledAt,
	}))

	rows, err := store.pool.Query(ctx, `
		SELECT tool, args_digest, outcome, error_text, duration_ms, called_at
		FROM ai.mcp_tool_calls
		WHERE capability = $1
		ORDER BY id
	`, capability)
	require.NoError(t, err)
	defer rows.Close()

	type row struct {
		tool       string
		digest     string
		outcome    string
		errorText  string
		durationMS int64
		calledAt   time.Time
	}
	var got []row
	for rows.Next() {
		var r row
		require.NoError(t, rows.Scan(&r.tool, &r.digest, &r.outcome, &r.errorText, &r.durationMS, &r.calledAt))
		got = append(got, r)
	}
	require.NoError(t, rows.Err())
	require.Len(t, got, 2, "成功与失败的调用都必须落库")

	assert.Equal(t, "data.ohlcv", got[0].tool)
	assert.Equal(t, MCPOutcomeOK, got[0].outcome)
	assert.Empty(t, got[0].errorText)
	assert.Equal(t, int64(12), got[0].durationMS)
	assert.Equal(t, digest, got[0].digest)

	assert.Equal(t, "factor.compute", got[1].tool)
	assert.Equal(t, MCPOutcomeError, got[1].outcome)
	assert.Equal(t, "downstream timeout", got[1].errorText)
	assert.True(t, got[1].calledAt.Equal(calledAt), "called_at 必须按调用方给的时刻落库")

	// 枚举外取值在写库前就被拒，不把 CHECK 违例丢给调用方。
	err = store.RecordMCPToolCall(ctx, MCPToolCall{
		Capability: capability,
		Tool:       "data.ohlcv",
		Outcome:    "bogus",
		CalledAt:   calledAt,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "bogus")
}
