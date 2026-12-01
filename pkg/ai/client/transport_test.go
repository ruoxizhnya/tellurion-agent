package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-agent/pkg/ai/tools"
)

type countingRT struct {
	calls int
}

func (c *countingRT) RoundTrip(*http.Request) (*http.Response, error) {
	c.calls++
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader("{}")),
	}, nil
}

type okSink struct{ rows int }

func (s *okSink) RecordNetworkDenial(context.Context, *tools.NetworkDenial) error {
	s.rows++
	return nil
}

// TestWithTransport_AllToolFacingClients 钉住「工具侧 client 真挂了闸门」：
// 每个要在工具里做出网调用的客户端都必须接受 transport 注入，并且不注入时
// 保持默认行为（流水线侧的实例不受影响）。
func TestWithTransport_AllToolFacingClients(t *testing.T) {
	rt := &countingRT{}

	assert.Equal(t, rt, NewBacktestClient("http://core:8080", WithTransport(rt)).httpClient.Transport)
	assert.Equal(t, rt, NewFactorClient("http://core:8080", WithTransport(rt)).httpClient.Transport)
	assert.Equal(t, rt, NewStrategyClient("http://core:8080", WithTransport(rt)).httpClient.Transport)
	assert.Equal(t, rt, NewRiskClient("http://core:8080", WithTransport(rt)).httpClient.Transport)
	assert.Equal(t, rt, NewReferenceDataClient("http://core:8080", WithTransport(rt)).httpClient.Transport)
	assert.Equal(t, rt, NewExpressionClient("http://core:8080", WithTransport(rt)).httpClient.Transport)

	assert.Nil(t, NewFactorClient("http://core:8080").httpClient.Transport,
		"不注入 transport 时保持标准库默认，不擅自加闸门")
}

// TestTransportGuardDeniesUndeclared 钉住闸门语义在客户端上生效：
// 没有工具许可 ⇒ 声明外/未声明一律拒绝，且拒绝留痕。
func TestTransportGuardDeniesUndeclared(t *testing.T) {
	sink := &okSink{}
	transport := &countingRT{}
	guard := tools.NewNetworkGuard(transport, sink)
	client := NewFactorClient("http://data.internal:8081", WithTransport(guard))

	_, err := client.httpClient.Get("http://data.internal:8081/factors")
	var denial *tools.NetworkDenial
	require.ErrorAs(t, err, &denial)
	assert.Equal(t, tools.NetworkDenialNoPermit, denial.Kind)
	assert.Equal(t, 0, transport.calls, "没有许可时不得发起真实请求")
	assert.Equal(t, 1, sink.rows)

	ctx := tools.WithNetworkPermit(context.Background(), "factor.compute",
		[]tools.NetworkTarget{{Protocol: "http", Host: "data.internal", Port: 8081}}, true)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://data.internal:8081/factors", nil)
	require.NoError(t, err)
	resp, err := client.httpClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, 1, transport.calls)
}

// TestCloneWithTransport 钉住「工具用/流水线用两个实例」的分法：
// 副本挂闸门，原实例保持原 transport，互不污染。
func TestCloneWithTransport(t *testing.T) {
	original := NewBacktestClient("http://core:8080")
	rt := &countingRT{}
	toolSide := original.CloneWithTransport(rt)

	require.NotSame(t, original, toolSide)
	assert.Equal(t, rt, toolSide.httpClient.Transport)
	assert.Nil(t, original.httpClient.Transport, "原实例（流水线侧）不得被挂上闸门")
	assert.Equal(t, original.httpClient.Timeout, toolSide.httpClient.Timeout, "超时等配置随副本走")

	assert.Same(t, original, original.CloneWithTransport(nil), "nil transport 不产生副本")
}

// TestGuardDenialIsSentinel 确认哨兵可被 errors.Is 分类（调用方按「策略
// 拒绝」重试/上报，而不是当成网络抖动）。
func TestGuardDenialIsSentinel(t *testing.T) {
	guard := tools.NewNetworkGuard(&countingRT{}, &okSink{})
	_, err := guard.RoundTrip(mustReq(t, "http://evil.example/x"))
	assert.True(t, errors.Is(err, tools.ErrNetworkDenied))
}

func mustReq(t *testing.T, rawURL string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	require.NoError(t, err)
	return req
}
