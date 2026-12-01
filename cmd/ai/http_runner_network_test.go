package main

import (
	"context"
	"testing"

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
