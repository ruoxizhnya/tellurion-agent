package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-agent/pkg/ai/client"
	"tellurion-agent/pkg/ai/tools"
	"tellurion-agent/pkg/ai/tools/builtin"
)

// targetSource 是带出网声明的成分读面替身。
type targetSource struct{ targets []tools.NetworkTarget }

func (s *targetSource) FetchIndexConstituents(context.Context, string) ([]builtin.IndexConstituent, error) {
	return nil, nil
}

func (s *targetSource) NetworkTargets() []tools.NetworkTarget { return s.targets }

// TestRunnerNetworkTargets 钉住「回测/walk-forward 工具声明的目标」：
// core 与 data 两条腿都要在，少一条运行期就会被闸门拒（fail-closed）。
func TestRunnerNetworkTargets(t *testing.T) {
	core := client.NewBacktestClient("http://core.internal:8080")
	data := &targetSource{targets: []tools.NetworkTarget{
		{Protocol: "http", Host: "data.internal", Port: 8081},
	}}

	runner := NewHTTPBacktestRunner(core, NewStockPoolResolver(data))
	targets := runner.NetworkTargets()
	require.Len(t, targets, 2)
	assert.Equal(t, "http://core.internal:8080", targets[0].String())
	assert.Equal(t, "http://data.internal:8081", targets[1].String())

	toolTargets, declared := tools.DeclaredNetworkTargets(builtin.NewBacktestTool(runner))
	require.True(t, declared)
	assert.Equal(t, targets, toolTargets, "工具声明必须与 runner 的两条腿一致")

	wf := NewHTTPWalkForwardRunner(core)
	require.Len(t, wf.NetworkTargets(), 1)
	assert.Equal(t, "http://core.internal:8080", wf.NetworkTargets()[0].String())
}

// ─── 「data 先于 core」不是靠巧合 ─────────────────────────────────────

type seqRecorder struct {
	mu    sync.Mutex
	steps []string
}

func (r *seqRecorder) add(step string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.steps = append(r.steps, step)
}

func (r *seqRecorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.steps...)
}

// orderedSource 记录 data 读面被调用，并能按需失败。
type orderedSource struct {
	rec *seqRecorder
	err error
}

func (s *orderedSource) FetchIndexConstituents(context.Context, string) ([]builtin.IndexConstituent, error) {
	s.rec.add("data")
	if s.err != nil {
		return nil, s.err
	}
	return []builtin.IndexConstituent{{
		Symbol:    "000001.SZ",
		IndexCode: "csi300",
		InDate:    time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
	}}, nil
}

func (s *orderedSource) NetworkTargets() []tools.NetworkTarget {
	return []tools.NetworkTarget{{Protocol: "http", Host: "data.internal", Port: 8081}}
}

// seqTransport 记录 core 被调用；返回一个不含 result 的响应，结果如何不重要。
type seqTransport struct{ rec *seqRecorder }

func (t *seqTransport) RoundTrip(*http.Request) (*http.Response, error) {
	t.rec.add("core")
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(`{}`)),
	}, nil
}

// TestBacktestRunner_AliasResolutionHitsDataFirst 钉住「别名解析先打 data」：
// 把解析改成直接打 core（或删掉 data 腿），第一步就不再是 data，用例必红。
func TestBacktestRunner_AliasResolutionHitsDataFirst(t *testing.T) {
	rec := &seqRecorder{}
	core := client.NewBacktestClient("http://core.internal:8080",
		client.WithTransport(&seqTransport{rec: rec}))
	runner := NewHTTPBacktestRunner(core, NewStockPoolResolver(&orderedSource{rec: rec}))

	// 结果不重要（本金闸门可能在 client 层先拒），这里只钉依赖被调用的顺序。
	_, _ = runner.RunBacktest(context.Background(), "momentum", []string{"csi300"},
		"2024-01-01", "2024-03-01")

	steps := rec.snapshot()
	require.NotEmpty(t, steps, "别名解析必须真的走 data 读面")
	assert.Equal(t, "data", steps[0],
		"别名解析必须先打 data 再打 core；第一步是 core 说明 data 腿被绕过或删掉了")
}

// TestBacktestRunner_DataFailureStopsBeforeCore 钉住 fail-closed：
// data 读面失败时不得继续打 core（把未解析的别名发出去只会换回含糊的 400）。
func TestBacktestRunner_DataFailureStopsBeforeCore(t *testing.T) {
	rec := &seqRecorder{}
	core := client.NewBacktestClient("http://core.internal:8080",
		client.WithTransport(&seqTransport{rec: rec}))
	runner := NewHTTPBacktestRunner(core, NewStockPoolResolver(&orderedSource{
		rec: rec, err: errors.New("data down"),
	}))

	_, err := runner.RunBacktest(context.Background(), "momentum", []string{"csi300"},
		"2024-01-01", "2024-03-01")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "data down")
	assert.Equal(t, []string{"data"}, rec.snapshot(), "data 失败后不得再打 core")
}
