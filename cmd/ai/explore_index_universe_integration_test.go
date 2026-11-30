package main

// 指数 universe 的真栈集成测试：`csi300` → data 时点成分 → 显式 stock_pool
// → core 回测真的跑在 300 只上。
//
// 串起两仓的当前分工：
//
//	agent 侧：universe 别名 → data `GET /index/{code}/constituents` → 按时点筛
//	data 侧：index_constituents 的当前快照（带 in_date / out_date）
//	core 侧：只认显式 stock_pool（index_code 展开已随数据面退役）
//
// 前置（缺任一项即 skip，跳过不是通过）：
//   - DATA_SERVICE_URL 指向活的 data-service（如 http://localhost:8081）
//   - ANALYSIS_URL 指向活的 analysis-service（如 http://localhost:8085）
//   - index_constituents 已灌数，且区间落在快照有效期内
//   - core 的 expression_template 可执行

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai/client"
	"tellurion-agent/pkg/ai/tools/builtin"
)

func TestIndexUniverse_ResolvesToPITPoolAndBacktests(t *testing.T) {
	dataURL := os.Getenv("DATA_SERVICE_URL")
	analysisURL := os.Getenv("ANALYSIS_URL")
	if dataURL == "" || analysisURL == "" {
		t.Skip("需要 DATA_SERVICE_URL 与 ANALYSIS_URL（活的 data-service / analysis-service）")
	}

	// 区间必须落在 index_constituents 快照（in_date）之后：早于快照会被
	// 解析器如实判成「没有时点成分」，那是正确行为（另有单测专测）。
	//
	// 区间刻意取 5 个交易日：core 的同步回测响应受服务级 WriteTimeout（60s）
	// 约束，300 只 × 更长区间会超时（超过 60s 的批量响应是 core 已登记的
	// 边界，异步化另立）。这里要证的是「别名 → 显式 300 只 → core 真跑」，
	// 不是回测时长。
	const startDate, endDate = "2026-11-09", "2026-11-13"

	resolver := NewStockPoolResolver(builtin.NewDataSourceClient(dataURL, nil))
	pool, err := resolver.Resolve(context.Background(), []string{"csi300"}, startDate, endDate)
	require.NoError(t, err, "csi300 必须能解析成显式成分股")
	require.NotEmpty(t, pool)
	require.NotContains(t, pool, "csi300", "票池里不能再残留别名")

	opts := []client.Option{client.WithInsecureLoopback()}
	if token := os.Getenv("ANALYSIS_BEARER_TOKEN"); token != "" {
		opts = append(opts, client.WithBearerToken(token))
	}
	runner := NewHTTPBacktestRunner(client.NewBacktestClient(analysisURL, opts...), resolver)

	res, err := runner.RunBacktestWithParams(
		context.Background(), "expression_template",
		map[string]any{"signal_expr": "close > 0", "lookback": 2},
		pool, startDate, endDate,
	)
	require.NoError(t, err)
	require.NotNil(t, res)
	require.NotNil(t, res.UniverseMaxSize, "UniverseMaxSize 必须是测量值而不是 nil（未评估）")
	require.Equal(t, len(pool), *res.UniverseMaxSize, "回测票池规模必须等于解析出来的成分数")

	t.Logf("端到端（HTTP）：csi300 → %d 只显式成分（%s..%s），trades=%d，invalid=%v",
		len(pool), startDate, endDate, res.TotalTrades, res.InvalidReasons)
}
