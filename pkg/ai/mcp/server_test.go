package mcp

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-agent/pkg/ai"
	"tellurion-agent/pkg/ai/tools"
	"tellurion-agent/pkg/aistore"
)

// probeTool 是只读 Server 用例的最小工具：名字决定副作用等级（走真实的
// tools.Classify 表），Execute 记调用次数，用来证明「拒绝发生在执行之前」。
type probeTool struct {
	name   string
	params []tools.Parameter
	result interface{}
	err    error

	mu    sync.Mutex
	calls int
}

func (p *probeTool) Name() string                  { return p.name }
func (p *probeTool) Description() string           { return "probe: " + p.name }
func (p *probeTool) Parameters() []tools.Parameter { return p.params }
func (p *probeTool) OutputSchema() tools.OutputSchema {
	return tools.OutputSchema{Type: "object"}
}

func (p *probeTool) Execute(context.Context, map[string]interface{}) (interface{}, error) {
	p.mu.Lock()
	p.calls++
	p.mu.Unlock()
	if p.err != nil {
		return nil, p.err
	}
	if p.result == nil {
		return "ok", nil
	}
	return p.result, nil
}

func (p *probeTool) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

// recordingSink 收集审计行。
type recordingSink struct {
	mu    sync.Mutex
	calls []aistore.MCPToolCall
	err   error
}

func (r *recordingSink) RecordMCPToolCall(_ context.Context, call aistore.MCPToolCall) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	r.calls = append(r.calls, call)
	return nil
}

func (r *recordingSink) records() []aistore.MCPToolCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]aistore.MCPToolCall, len(r.calls))
	copy(out, r.calls)
	return out
}

// newTestServer 装配一个只读 Server：四个工具覆盖只读/写两类，五份能力声明
// 覆盖白名单、路径与限额。
func newTestServer(t *testing.T) (*Server, map[string]*probeTool, *recordingSink) {
	t.Helper()
	reg := tools.NewRegistry()
	probes := map[string]*probeTool{
		"data.ohlcv":       {name: "data.ohlcv", params: []tools.Parameter{{Name: "symbol", Type: "string"}}},
		"factor.compute":   {name: "factor.compute", params: []tools.Parameter{{Name: "expression", Type: "string"}}},
		"research.profile": {name: "research.profile", params: []tools.Parameter{{Name: "path", Type: "string"}}},
		"save_factor":      {name: "save_factor", params: []tools.Parameter{{Name: "name", Type: "string"}}},
	}
	for _, probe := range probes {
		require.NoError(t, reg.Register(probe))
	}

	sink := &recordingSink{}
	server, err := NewReadOnlyServer(reg, []Capability{
		{Name: "agent-readonly", Tools: []string{"data.ohlcv"}},
		{Name: "agent-tight", Tools: []string{"data.ohlcv"}},
		{Name: "agent-write", Tools: []string{"data.ohlcv", "save_factor"}},
		{Name: "agent-paths", Tools: []string{"research.profile"}},
		{Name: "agent-limited", Tools: []string{"data.ohlcv"}, MaxCallsPerMin: 1},
	}, sink)
	require.NoError(t, err)
	return server, probes, sink
}

// TestReadOnlyServer 是 E-V39-1 的判据：只读 Server 只暴露只读工具，写能力
// 即使被写进白名单也不启用（拒绝而不是降级），且每次拒绝都留审计。
func TestReadOnlyServer(t *testing.T) {
	ctx := context.Background()

	t.Run("只列出只读且在白名单内的工具", func(t *testing.T) {
		server, _, _ := newTestServer(t)

		list, err := server.ListTools("agent-readonly")
		require.NoError(t, err)
		require.Len(t, list, 1)
		assert.Equal(t, "data.ohlcv", list[0].Name)
		assert.NotEmpty(t, list[0].Parameters, "列出的工具要带 schema，外部 agent 才能免试错调用")

		// 写工具被写进了白名单也不出现：白名单不能解锁写能力。
		writeList, err := server.ListTools("agent-write")
		require.NoError(t, err)
		require.Len(t, writeList, 1)
		assert.Equal(t, "data.ohlcv", writeList[0].Name)
	})

	t.Run("写工具一律拒绝且不执行", func(t *testing.T) {
		server, probes, sink := newTestServer(t)

		_, err := server.CallTool(ctx, "agent-write", "save_factor", map[string]interface{}{"name": "f1"})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrWriteUnsupported), "写能力未启用要可归类")
		assert.False(t, errors.Is(err, ErrCapabilityDenied), "「未启用」与「越权」是两类拒绝，不能混为一谈")

		var unsupported *UnsupportedError
		require.True(t, errors.As(err, &unsupported))
		assert.Equal(t, "save_factor", unsupported.Tool)
		assert.Equal(t, tools.SideEffectWrite, unsupported.SideEffect)

		assert.Equal(t, 0, probes["save_factor"].callCount(), "拒绝必须发生在执行之前，不是执行后再报错")

		records := sink.records()
		require.Len(t, records, 1, "被拒绝的写调用也要留证")
		assert.Equal(t, ai.MCPOutcomeUnsupported, records[0].Outcome)
		assert.Equal(t, "agent-write", records[0].Capability)
	})

	t.Run("声明与运行时一致：只读开、写关", func(t *testing.T) {
		server, _, _ := newTestServer(t)

		declaration := server.Declaration()
		assert.True(t, declaration.Read)
		assert.False(t, declaration.Write, "写能力必须声明为未启用")

		// 声明为未启用的那条，运行时必须真的拒绝（同一份判据的两半）。
		if !declaration.Write {
			_, err := server.CallTool(ctx, "agent-write", "save_factor", map[string]interface{}{"name": "f1"})
			assert.True(t, errors.Is(err, ErrWriteUnsupported))
		}
	})

	t.Run("白名单外的只读工具越权拒绝", func(t *testing.T) {
		server, probes, sink := newTestServer(t)

		_, err := server.CallTool(ctx, "agent-tight", "factor.compute", map[string]interface{}{"expression": "close"})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrCapabilityDenied))

		var denial *Denial
		require.True(t, errors.As(err, &denial))
		assert.Equal(t, "tool", denial.Kind)
		assert.Equal(t, "factor.compute", denial.Subject)
		assert.Equal(t, 0, probes["factor.compute"].callCount())

		records := sink.records()
		require.Len(t, records, 1)
		assert.Equal(t, ai.MCPOutcomeDenied, records[0].Outcome)
	})

	t.Run("未知能力主体拒绝且留证", func(t *testing.T) {
		server, _, sink := newTestServer(t)

		_, err := server.CallTool(ctx, "ghost", "data.ohlcv", map[string]interface{}{"symbol": "600519"})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrCapabilityDenied))

		var denial *Denial
		require.True(t, errors.As(err, &denial))
		assert.Equal(t, "capability", denial.Kind)

		records := sink.records()
		require.Len(t, records, 1)
		assert.Equal(t, "ghost", records[0].Capability)
	})

	t.Run("路径入参越权拒绝", func(t *testing.T) {
		server, probes, sink := newTestServer(t)

		// agent-paths 没有登记任何路径前缀 ⇒ 任何路径入参都拒绝。
		_, err := server.CallTool(ctx, "agent-paths", "research.profile",
			map[string]interface{}{"path": `C:\Windows\System32\drivers\etc\hosts`})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrCapabilityDenied))
		assert.Equal(t, 0, probes["research.profile"].callCount())

		records := sink.records()
		require.Len(t, records, 1)
		assert.Equal(t, ai.MCPOutcomeDenied, records[0].Outcome)
	})

	t.Run("合法只读调用执行一次并留证", func(t *testing.T) {
		server, probes, sink := newTestServer(t)

		result, err := server.CallTool(ctx, "agent-readonly", "data.ohlcv", map[string]interface{}{"symbol": "600519"})
		require.NoError(t, err)
		assert.Equal(t, "ok", result)
		assert.Equal(t, 1, probes["data.ohlcv"].callCount())

		records := sink.records()
		require.Len(t, records, 1)
		assert.Equal(t, ai.MCPOutcomeOK, records[0].Outcome)
		assert.Len(t, records[0].ArgsDigest, 64, "审计只落入参摘要")
		assert.NotContains(t, records[0].ArgsDigest, "600519")
	})

	t.Run("schema 违规不执行且记 error", func(t *testing.T) {
		server, probes, sink := newTestServer(t)

		probes["data.ohlcv"].params[0].Required = true
		_, err := server.CallTool(ctx, "agent-readonly", "data.ohlcv", map[string]interface{}{})
		require.Error(t, err)
		assert.True(t, errors.Is(err, tools.ErrInvalidArgs), "非法入参要能归类到 ErrInvalidArgs")
		assert.Equal(t, 0, probes["data.ohlcv"].callCount())

		records := sink.records()
		require.Len(t, records, 1)
		assert.Equal(t, ai.MCPOutcomeError, records[0].Outcome)
		assert.Contains(t, records[0].ErrorText, "symbol", "审计要能说清是哪个字段不合法")
	})

	t.Run("未知工具是调用失败而非策略拒绝", func(t *testing.T) {
		server, _, sink := newTestServer(t)

		_, err := server.CallTool(ctx, "agent-readonly", "ghost.tool", nil)
		require.Error(t, err)
		assert.True(t, errors.Is(err, tools.ErrToolNotRegistered))
		assert.False(t, errors.Is(err, ErrCapabilityDenied))

		records := sink.records()
		require.Len(t, records, 1)
		assert.Equal(t, ai.MCPOutcomeError, records[0].Outcome)
	})

	t.Run("超限阻断并留证", func(t *testing.T) {
		server, probes, sink := newTestServer(t)

		_, err := server.CallTool(ctx, "agent-limited", "data.ohlcv", map[string]interface{}{"symbol": "600519"})
		require.NoError(t, err)

		_, err = server.CallTool(ctx, "agent-limited", "data.ohlcv", map[string]interface{}{"symbol": "600519"})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ai.ErrMCPQuotaExceeded))
		assert.Equal(t, 1, probes["data.ohlcv"].callCount(), "被限流的调用不得到达工具")

		records := sink.records()
		require.Len(t, records, 2)
		assert.Equal(t, ai.MCPOutcomeQuotaRejected, records[1].Outcome)
	})

	t.Run("审计写不进去时拒绝被如实带出", func(t *testing.T) {
		server, _, sink := newTestServer(t)
		sink.err = errors.New("db down")

		_, err := server.CallTool(ctx, "agent-tight", "factor.compute", map[string]interface{}{"expression": "close"})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrCapabilityDenied), "拒绝原因不能被审计故障吞掉")
		assert.True(t, errors.Is(err, ai.ErrMCPAuditUnavailable))
	})

	t.Run("装配错误在启动期暴露", func(t *testing.T) {
		_, err := NewReadOnlyServer(nil, nil, &recordingSink{})
		require.Error(t, err)

		_, err = NewReadOnlyServer(tools.NewRegistry(), nil, nil)
		require.Error(t, err, "没有审计面不装配")

		_, err = NewReadOnlyServer(tools.NewRegistry(), []Capability{{Tools: []string{"data.ohlcv"}}}, &recordingSink{})
		require.Error(t, err, "capability 必须有名（审计坐标）")

		_, err = NewReadOnlyServer(tools.NewRegistry(), []Capability{
			{Name: "dup"}, {Name: "dup"},
		}, &recordingSink{})
		require.Error(t, err, "重复登记的能力主体必须拒绝")
	})
}
