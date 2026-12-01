package ai

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-agent/pkg/aistore"
)

// fakeMCPAuditSink 记录每一次审计写入；err 非空时模拟落库失败。
type fakeMCPAuditSink struct {
	mu    sync.Mutex
	calls []aistore.MCPToolCall
	err   error
}

func (f *fakeMCPAuditSink) RecordMCPToolCall(_ context.Context, call aistore.MCPToolCall) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.calls = append(f.calls, call)
	return nil
}

func (f *fakeMCPAuditSink) records() []aistore.MCPToolCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]aistore.MCPToolCall, len(f.calls))
	copy(out, f.calls)
	return out
}

// TestMCPAudit 是 E-V39-4 的判据：超限必须阻断且留证；调用失败不能丢审计；
// 审计写不进去时结果不算交付。
func TestMCPAudit(t *testing.T) {
	ctx := context.Background()
	okFn := func(context.Context) (interface{}, error) { return "ok", nil }

	t.Run("成功与失败的调用都留一条审计", func(t *testing.T) {
		sink := &fakeMCPAuditSink{}
		gate, err := NewAuditGate(sink, nil)
		require.NoError(t, err)

		result, err := gate.Call(ctx, MCPCallMeta{
			Capability: "agent-readonly",
			Tool:       "data.ohlcv",
			Args:       map[string]interface{}{"symbol": "600519"},
		}, okFn)
		require.NoError(t, err)
		assert.Equal(t, "ok", result)

		callErr := errors.New("downstream timeout")
		_, err = gate.Call(ctx, MCPCallMeta{
			Capability: "agent-readonly",
			Tool:       "factor.compute",
			Args:       map[string]interface{}{"expression": "close/mean(close,20)"},
		}, func(context.Context) (interface{}, error) { return nil, callErr })
		require.ErrorIs(t, err, callErr, "工具错误必须原样透传")

		records := sink.records()
		require.Len(t, records, 2, "失败的那次调用也必须留审计")

		first := records[0]
		assert.Equal(t, MCPOutcomeOK, first.Outcome)
		assert.Equal(t, "agent-readonly", first.Capability)
		assert.Equal(t, "data.ohlcv", first.Tool)
		assert.Empty(t, first.ErrorText)
		assert.Len(t, first.ArgsDigest, 64, "入参落摘要（SHA-256 hex），不落原文")
		assert.False(t, first.CalledAt.IsZero())

		second := records[1]
		assert.Equal(t, MCPOutcomeError, second.Outcome)
		assert.Contains(t, second.ErrorText, "downstream timeout", "审计要能说清为什么失败")
	})

	t.Run("超限调用在到达工具前被阻断且照样留证", func(t *testing.T) {
		sink := &fakeMCPAuditSink{}
		gate, err := NewAuditGate(sink, NewLimiterWithRate(1, 1))
		require.NoError(t, err)

		invoked := 0
		fn := func(context.Context) (interface{}, error) {
			invoked++
			return "ok", nil
		}

		_, err = gate.Call(ctx, MCPCallMeta{Capability: "agent-readonly", Tool: "data.ohlcv"}, fn)
		require.NoError(t, err)

		_, err = gate.Call(ctx, MCPCallMeta{Capability: "agent-readonly", Tool: "data.ohlcv"}, fn)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrMCPQuotaExceeded), "超限必须阻断，而不是默默放行")
		assert.Equal(t, 1, invoked, "被限流的调用不得到达工具")

		records := sink.records()
		require.Len(t, records, 2)
		assert.Equal(t, MCPOutcomeOK, records[0].Outcome)
		assert.Equal(t, MCPOutcomeQuotaRejected, records[1].Outcome)
		assert.Contains(t, records[1].ErrorText, "超出限额")
	})

	t.Run("审计写入失败时结果不算交付", func(t *testing.T) {
		sink := &fakeMCPAuditSink{err: errors.New("db down")}
		gate, err := NewAuditGate(sink, nil)
		require.NoError(t, err)

		result, err := gate.Call(ctx, MCPCallMeta{Capability: "agent-readonly", Tool: "data.ohlcv"}, okFn)
		require.Error(t, err)
		assert.Nil(t, result, "没有审计的成功结果不得返回")
		assert.True(t, errors.Is(err, ErrMCPAuditUnavailable))

		callErr := errors.New("tool exploded")
		_, err = gate.Call(ctx, MCPCallMeta{Capability: "agent-readonly", Tool: "data.ohlcv"},
			func(context.Context) (interface{}, error) { return nil, callErr })
		require.Error(t, err)
		assert.True(t, errors.Is(err, callErr), "工具错误不能被审计错误吞掉")
		assert.True(t, errors.Is(err, ErrMCPAuditUnavailable))
	})

	t.Run("拒绝路径也能留证", func(t *testing.T) {
		sink := &fakeMCPAuditSink{}
		gate, err := NewAuditGate(sink, nil)
		require.NoError(t, err)

		denial := errors.New("capability denied")
		require.NoError(t, gate.Record(ctx, MCPCallMeta{Capability: "agent-readonly", Tool: "save_factor"},
			MCPOutcomeDenied, denial, 0))

		records := sink.records()
		require.Len(t, records, 1)
		assert.Equal(t, MCPOutcomeDenied, records[0].Outcome)
		assert.Contains(t, records[0].ErrorText, "capability denied")
	})

	t.Run("入参摘要稳定且不暴露原文", func(t *testing.T) {
		a := DigestArgs(map[string]interface{}{"symbol": "600519", "limit": 20.0})
		b := DigestArgs(map[string]interface{}{"limit": 20.0, "symbol": "600519"})
		assert.Equal(t, a, b, "同一份入参（键序不同）必须得到同一摘要")
		assert.Len(t, a, 64)
		assert.NotContains(t, a, "600519")

		assert.Equal(t, DigestArgs(nil), DigestArgs(map[string]interface{}{}))
		assert.Equal(t, "<unhashable>", DigestArgs(map[string]interface{}{"fn": func() {}}),
			"摘要不可得时如实标明，不伪造哈希")
	})

	t.Run("outcome 枚举与 aistore 落库校验一致", func(t *testing.T) {
		for _, outcome := range []string{
			MCPOutcomeOK, MCPOutcomeError, MCPOutcomeDenied,
			MCPOutcomeUnsupported, MCPOutcomeQuotaRejected,
		} {
			assert.True(t, aistore.ValidMCPOutcome(outcome),
				"ai 侧 outcome %q 必须被 aistore 接受，否则审计落库才报错", outcome)
		}
	})

	t.Run("没有审计面不装配闸门", func(t *testing.T) {
		_, err := NewAuditGate(nil, nil)
		require.Error(t, err)
	})

	t.Run("审计时刻取注入时钟", func(t *testing.T) {
		sink := &fakeMCPAuditSink{}
		gate, err := NewAuditGate(sink, nil)
		require.NoError(t, err)
		fixed := time.Date(2026, 12, 1, 8, 30, 0, 0, time.UTC)
		gate.WithClock(func() time.Time { return fixed })

		_, err = gate.Call(ctx, MCPCallMeta{Capability: "agent-readonly", Tool: "data.ohlcv"}, okFn)
		require.NoError(t, err)
		require.Len(t, sink.records(), 1)
		assert.True(t, sink.records()[0].CalledAt.Equal(fixed))
	})
}
