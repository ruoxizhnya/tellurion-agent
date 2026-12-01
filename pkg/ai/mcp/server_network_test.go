package mcp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-agent/pkg/ai"
	"tellurion-agent/pkg/ai/tools"
	"tellurion-agent/pkg/aistore"
)

// ─── 出网声明夹具 ─────────────────────────────────────────────────────

// netProbeBase 是声明型与未声明型工具共用的一半：Execute 通过挂了闸门的
// client 发一次真实 HTTP，用来证明「声明外/未声明的访问在连接前被拒」。
type netProbeBase struct {
	name       string
	targets    []tools.NetworkTarget
	client     *http.Client
	requestURL string
	// swallow 模拟「工具吞掉出网错误、返回一个空结果」的写法：留痕不能
	// 依赖工具把错误传出来。
	swallow bool

	mu    sync.Mutex
	calls int
}

func (n *netProbeBase) Name() string                  { return n.name }
func (n *netProbeBase) Description() string           { return "net probe: " + n.name }
func (n *netProbeBase) Parameters() []tools.Parameter { return nil }
func (n *netProbeBase) OutputSchema() tools.OutputSchema {
	return tools.OutputSchema{Type: "string"}
}

func (n *netProbeBase) Execute(ctx context.Context, _ map[string]interface{}) (interface{}, error) {
	n.mu.Lock()
	n.calls++
	n.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, n.requestURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := n.client.Do(req)
	if err != nil {
		if n.swallow {
			return "empty", nil
		}
		return nil, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return "ok", nil
}

// netProbeTool 实现了 NetworkDeclarer（声明可能为空集合）。
type netProbeTool struct{ netProbeBase }

func (n *netProbeTool) DeclareNetwork() []tools.NetworkTarget { return n.targets }

// plainNetProbeTool 不实现 NetworkDeclarer：它与「声明了空集合」都必须被拒，
// 但拒绝种类不同（undeclared vs out_of_scope）。
type plainNetProbeTool struct{ netProbeBase }

type stubTransport struct {
	calls int
}

func (s *stubTransport) RoundTrip(*http.Request) (*http.Response, error) {
	s.calls++
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
	}, nil
}

// newNetServer 装配只读 Server + 出网闸门 + 审计 sink。
func newNetServer(t *testing.T, tool tools.Tool, setClient func(*http.Client)) (*Server, *recordingSink, *stubTransport) {
	t.Helper()
	reg := tools.NewRegistry()
	require.NoError(t, reg.Register(tool))

	sink := &recordingSink{}
	transport := &stubTransport{}
	gate, err := ai.NewAuditGate(sink, nil)
	require.NoError(t, err)
	setClient(tools.NewNetworkGuard(transport, gate).HTTPClient(0))

	server, err := NewReadOnlyServer(reg, []Capability{
		{Name: "agent-readonly", Tools: []string{tool.Name()}},
	}, sink)
	require.NoError(t, err)
	return server, sink, transport
}

// deniedRows 抽出 outcome=denied 的审计行。
func deniedRows(sink *recordingSink) []aistore.MCPToolCall {
	out := make([]aistore.MCPToolCall, 0)
	for _, call := range sink.records() {
		if call.Outcome == aistore.MCPOutcomeDenied {
			out = append(out, call)
		}
	}
	return out
}

// TestNetworkDeclaration 是「MCP 工具出网声明式」的端到端判据：
// 未声明即拒、声明外即拒、命中才放行，且每一次拒绝都能回答
// 谁 / 哪个工具 / 想访问什么 / 何时被拒。
func TestNetworkDeclaration(t *testing.T) {
	declared := []tools.NetworkTarget{{Protocol: "http", Host: "data.internal", Port: 8081}}

	t.Run("声明外目标被拒且留痕四要素齐全", func(t *testing.T) {
		tool := &netProbeTool{netProbeBase{
			name: "data.ohlcv", targets: declared,
			requestURL: "http://127.0.0.1:9090/steal",
		}}
		server, sink, transport := newNetServer(t, tool, func(c *http.Client) { tool.client = c })

		_, err := server.CallTool(context.Background(), "agent-readonly", "data.ohlcv", nil)
		var denial *tools.NetworkDenial
		require.ErrorAs(t, err, &denial)
		assert.True(t, errors.Is(err, tools.ErrNetworkDenied))
		assert.Equal(t, tools.NetworkDenialOutOfScope, denial.Kind)
		assert.Equal(t, 0, transport.calls, "声明外请求一次都不能发出")

		rows := deniedRows(sink)
		require.NotEmpty(t, rows, "被拒绝的调用必须留痕")
		row := rows[0]
		assert.Equal(t, "agent-readonly", row.Capability, "留痕要回答「谁」")
		assert.Equal(t, "data.ohlcv", row.Tool, "留痕要回答「哪个工具」")
		assert.Contains(t, row.ErrorText, "127.0.0.1:9090", "留痕要回答「想访问什么」")
		assert.NotZero(t, row.CalledAt, "留痕要回答「何时被拒」")
	})

	t.Run("未声明工具的出网被拒", func(t *testing.T) {
		tool := &plainNetProbeTool{netProbeBase{
			name:       "data.stocks",
			requestURL: "http://data.internal:8081/stocks",
		}}
		server, sink, transport := newNetServer(t, tool, func(c *http.Client) { tool.client = c })

		_, err := server.CallTool(context.Background(), "agent-readonly", "data.stocks", nil)
		var denial *tools.NetworkDenial
		require.ErrorAs(t, err, &denial)
		assert.Equal(t, tools.NetworkDenialUndeclared, denial.Kind)
		assert.Equal(t, 0, transport.calls)

		rows := deniedRows(sink)
		require.NotEmpty(t, rows)
		assert.Contains(t, rows[0].ErrorText, "未声明", "拒绝文案必须点名「工具没声明」")
	})

	t.Run("命中声明时放行并记 ok", func(t *testing.T) {
		tool := &netProbeTool{netProbeBase{
			name: "data.fundamentals", targets: declared,
			requestURL: "http://data.internal:8081/fundamentals/000001.SZ",
		}}
		server, sink, transport := newNetServer(t, tool, func(c *http.Client) { tool.client = c })

		result, err := server.CallTool(context.Background(), "agent-readonly", "data.fundamentals", nil)
		require.NoError(t, err)
		assert.Equal(t, "ok", result)
		assert.Equal(t, 1, transport.calls)
		assert.Empty(t, deniedRows(sink), "放行的调用不应有 denied 行")

		records := sink.records()
		require.Len(t, records, 1)
		assert.Equal(t, "ok", records[0].Outcome)
	})

	t.Run("工具吞掉出网错误也必须留痕", func(t *testing.T) {
		tool := &netProbeTool{netProbeBase{
			name: "data.ohlcv", targets: declared,
			requestURL: "http://metadata.google.internal:80/latest",
			swallow:    true,
		}}
		server, sink, transport := newNetServer(t, tool, func(c *http.Client) { tool.client = c })

		result, err := server.CallTool(context.Background(), "agent-readonly", "data.ohlcv", nil)
		require.NoError(t, err, "工具把错误吞掉了，调用本身看起来是成功的")
		assert.Equal(t, "empty", result)
		assert.Equal(t, 0, transport.calls)

		rows := deniedRows(sink)
		require.NotEmpty(t, rows, "留痕不得依赖工具是否把错误传出来")
		assert.Contains(t, rows[0].ErrorText, "metadata.google.internal")
	})
}
