package tools

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ─── 闸门夹具 ─────────────────────────────────────────────────────────

type captureDenialSink struct {
	denials     []*NetworkDenial
	callers     []string
	err         error
	recordCalls int
}

func (c *captureDenialSink) RecordNetworkDenial(ctx context.Context, denial *NetworkDenial) error {
	c.recordCalls++
	if c.err != nil {
		return c.err
	}
	c.denials = append(c.denials, denial)
	c.callers = append(c.callers, NetworkCallerFrom(ctx))
	return nil
}

type countingTransport struct {
	calls int
	err   error
}

func (c *countingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	c.calls++
	if c.err != nil {
		return nil, c.err
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader("ok")),
	}, nil
}

func newGuardedRequest(t *testing.T, ctx context.Context, rawURL string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	require.NoError(t, err)
	return req
}

// TestNetworkGuard 钉住运行期闸门：默认拒绝、声明外拒绝、命中放行、拒绝必留痕。
func TestNetworkGuard(t *testing.T) {
	permitTarget := NetworkTarget{Protocol: "http", Host: "data.internal", Port: 8081}
	base := func() *countingTransport { return &countingTransport{} }

	t.Run("没有许可一律拒绝", func(t *testing.T) {
		sink := &captureDenialSink{}
		transport := base()
		guard := NewNetworkGuard(transport, sink)

		_, err := guard.RoundTrip(newGuardedRequest(t, context.Background(), "http://data.internal:8081/x"))
		var denial *NetworkDenial
		require.ErrorAs(t, err, &denial)
		assert.True(t, errors.Is(err, ErrNetworkDenied))
		assert.Equal(t, NetworkDenialNoPermit, denial.Kind)
		assert.Equal(t, 0, transport.calls, "没有许可时不得发起真实请求")
		require.Equal(t, 1, sink.recordCalls, "拒绝必须留痕")
	})

	t.Run("工具未声明时拒绝", func(t *testing.T) {
		sink := &captureDenialSink{}
		transport := base()
		guard := NewNetworkGuard(transport, sink)
		ctx := WithNetworkPermit(context.Background(), "plain.tool", nil, false)

		_, err := guard.RoundTrip(newGuardedRequest(t, ctx, "http://data.internal:8081/x"))
		var denial *NetworkDenial
		require.ErrorAs(t, err, &denial)
		assert.Equal(t, NetworkDenialUndeclared, denial.Kind)
		assert.Equal(t, "plain.tool", denial.Tool)
		assert.Equal(t, 0, transport.calls)
		require.Equal(t, 1, sink.recordCalls)
	})

	t.Run("声明外目标拒绝", func(t *testing.T) {
		sink := &captureDenialSink{}
		transport := base()
		guard := NewNetworkGuard(transport, sink)
		ctx := WithNetworkPermit(context.Background(), "data.tool", []NetworkTarget{permitTarget}, true)

		for _, rawURL := range []string{
			"http://127.0.0.1:8081/x",      // 换主机
			"http://data.internal:9090/x",  // 换端口
			"https://data.internal:8081/x", // 换协议
		} {
			_, err := guard.RoundTrip(newGuardedRequest(t, ctx, rawURL))
			var denial *NetworkDenial
			require.ErrorAs(t, err, &denial, rawURL)
			assert.Equal(t, NetworkDenialOutOfScope, denial.Kind, rawURL)
			assert.Equal(t, "data.tool", denial.Tool)
			assert.Equal(t, []string{"http://data.internal:8081"}, denial.Declared)
		}
		assert.Equal(t, 0, transport.calls, "声明外的请求一次都不得发出")
		require.Equal(t, 3, sink.recordCalls)
	})

	t.Run("命中声明时放行", func(t *testing.T) {
		sink := &captureDenialSink{}
		transport := base()
		guard := NewNetworkGuard(transport, sink)
		ctx := WithNetworkPermit(context.Background(), "data.tool", []NetworkTarget{permitTarget}, true)

		resp, err := guard.RoundTrip(newGuardedRequest(t, ctx, "http://data.internal:8081/ohlcv"))
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, 1, transport.calls)
		assert.Empty(t, sink.denials)
	})

	t.Run("拒绝留痕带调用主体", func(t *testing.T) {
		sink := &captureDenialSink{}
		guard := NewNetworkGuard(base(), sink)
		ctx := WithNetworkCaller(
			WithNetworkPermit(context.Background(), "data.tool", []NetworkTarget{permitTarget}, true),
			"hermes")

		_, err := guard.RoundTrip(newGuardedRequest(t, ctx, "http://evil.example:80/x"))
		require.Error(t, err)
		require.Len(t, sink.callers, 1)
		assert.Equal(t, "hermes", sink.callers[0], "留痕必须回答「谁」")
		require.Len(t, sink.denials, 1)
		assert.Equal(t, "http://evil.example:80", sink.denials[0].Target)
		assert.False(t, sink.denials[0].At.IsZero(), "留痕必须带拒绝时刻")
	})

	t.Run("留痕失败不把拒绝变成放行", func(t *testing.T) {
		transport := base()
		guard := NewNetworkGuard(transport, &captureDenialSink{err: errors.New("db down")})
		ctx := WithNetworkPermit(context.Background(), "data.tool", nil, false)

		_, err := guard.RoundTrip(newGuardedRequest(t, ctx, "http://data.internal:8081/x"))
		var denial *NetworkDenial
		require.ErrorAs(t, err, &denial, "拒绝仍然是拒绝")
		assert.True(t, errors.Is(err, ErrNetworkDenied))
		assert.True(t, errors.Is(err, ErrNetworkAuditUnavailable), "没记下来必须显式暴露")
		assert.Equal(t, 0, transport.calls)
	})

	t.Run("未装配审计 sink 时拒绝并显式报错", func(t *testing.T) {
		transport := base()
		guard := NewNetworkGuard(transport, nil)
		ctx := WithNetworkPermit(context.Background(), "data.tool", nil, false)

		_, err := guard.RoundTrip(newGuardedRequest(t, ctx, "http://data.internal:8081/x"))
		assert.True(t, errors.Is(err, ErrNetworkDenied))
		assert.True(t, errors.Is(err, ErrNetworkAuditUnavailable))
		assert.Equal(t, 0, transport.calls)
	})

	t.Run("HTTPClient 走同一道闸门", func(t *testing.T) {
		sink := &captureDenialSink{}
		transport := base()
		client := NewNetworkGuard(transport, sink).HTTPClient(0)
		ctx := WithNetworkPermit(context.Background(), "data.tool", []NetworkTarget{permitTarget}, true)

		resp, err := client.Get("http://evil.example/x") // 无许可上下文
		if err == nil {
			resp.Body.Close()
		}
		require.Error(t, err)
		var denial *NetworkDenial
		require.ErrorAs(t, err, &denial)
		assert.Equal(t, NetworkDenialNoPermit, denial.Kind)

		req := newGuardedRequest(t, ctx, "http://data.internal:8081/x")
		resp, err = client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, 1, transport.calls)
	})
}
