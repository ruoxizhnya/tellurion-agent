package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai/client"
	"tellurion-agent/pkg/ai/tools/builtin"
)

// runnerStub 记录假 core 收到的请求体，并按给定报文回包。
type runnerStub struct {
	body   string
	status int
	url    string
	reqs   []map[string]any
}

// declaredCapitalCtx 是测试里的**显式**本金声明（AD-3 起 core 必填）。
//
// 走的是生产同一条通道：pipeline 把 YAML 的 backtest.initial_capital 放进 ctx，
// 适配器原样搬进请求体。用例自己给值，不靠任何默认值。
func declaredCapitalCtx(capital float64) context.Context {
	return client.WithInitialCapital(context.Background(), capital)
}

func newRunnerStub(t *testing.T, body string) (*runnerStub, *HTTPBacktestRunner) {
	t.Helper()
	stub := &runnerStub{body: body, status: http.StatusOK}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		stub.reqs = append(stub.reqs, m)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(stub.status)
		_, _ = w.Write([]byte(stub.body))
	}))
	t.Cleanup(srv.Close)
	stub.url = srv.URL
	resolver := NewStockPoolResolver(&fakeConstituentSource{rows: map[string][]builtin.IndexConstituent{
		"000300.SH": {
			{Symbol: "600000.SH", InDate: time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC)},
			{Symbol: "000001.SZ", InDate: time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC)},
		},
	}})
	return stub, NewHTTPBacktestRunner(
		client.NewBacktestClient(srv.URL, client.WithInsecureLoopback()), resolver)
}

// TestHTTPBacktestRunner_SubmitsResolvedPoolAndParams 钉住两件事：
//   - universe: csi300 在出网前被换成显式成分股，请求体里没有 index_code
//     （core 的 index_code 展开已随数据面退役）；
//   - 表达式策略经 strategy_params 提交（QT-17 S3-c-3）。
func TestHTTPBacktestRunner_SubmitsResolvedPoolAndParams(t *testing.T) {
	stub, runner := newRunnerStub(t, runnerCompletedBody)

	res, err := runner.RunBacktestWithParams(
		declaredCapitalCtx(1_000_000), "expression_template",
		map[string]any{"signal_expr": "cs_rank(close) > 0.8"},
		[]string{"csi300"}, "2026-10-30", "2026-11-13",
	)
	require.NoError(t, err)
	require.NotNil(t, res)

	require.Len(t, stub.reqs, 1)
	body := stub.reqs[0]
	assert.Equal(t, "expression_template", body["strategy"])
	_, hasIndex := body["index_code"]
	assert.False(t, hasIndex, "index_code 已随数据面退役，不得再从本仓发出")
	assert.Equal(t, []any{"000001.SZ", "600000.SH"}, body["stock_pool"],
		"必须提交解析后的显式成分股")
	params, ok := body["strategy_params"].(map[string]any)
	require.True(t, ok, "strategy_params 必须随请求提交")
	assert.Equal(t, "cs_rank(close) > 0.8", params["signal_expr"])
}

// TestHTTPBacktestRunner_CarriesDeclaredInitialCapital 钉住本金（AD-3）在这一层
// 的形状：适配器只**搬运** ctx 里那份声明，出网体里 initial_capital 就是它。
// 用例给一个不等于生成器默认值的数（250000），防止「碰巧等于 1e6」蒙混过关。
func TestHTTPBacktestRunner_CarriesDeclaredInitialCapital(t *testing.T) {
	stub, runner := newRunnerStub(t, runnerCompletedBody)

	_, err := runner.RunBacktestWithParams(
		declaredCapitalCtx(250_000), "expression_template",
		map[string]any{"signal_expr": "cs_rank(close) > 0.8"},
		[]string{"600000.SH"}, "2026-10-30", "2026-11-13",
	)
	require.NoError(t, err)
	require.Len(t, stub.reqs, 1)
	assert.Equal(t, 250_000.0, stub.reqs[0]["initial_capital"],
		"出网体的本金必须是声明的那个值，不许被本层改写或代填")
}

// TestHTTPBacktestRunner_WithoutDeclaredCapitalFailClosed：没有声明（ctx 里没有
// 本金）就一次请求都不发，并点名缺的是哪一项 —— 这正是工具侧（backtest.run
// 没有 YAML）的合法结局：缺声明就停，不发明一个 1e6。
func TestHTTPBacktestRunner_WithoutDeclaredCapitalFailClosed(t *testing.T) {
	stub, runner := newRunnerStub(t, runnerCompletedBody)

	_, err := runner.RunBacktest(context.Background(), "momentum", []string{"600000.SH"}, "2026-10-30", "2026-11-13")
	require.Error(t, err)
	assert.True(t, errors.Is(err, client.ErrInitialCapitalInvalid),
		"必须按 ErrInitialCapitalInvalid 分类：%v", err)
	assert.Contains(t, err.Error(), "initial_capital")
	assert.Empty(t, stub.reqs, "缺本金声明时不得向 core 发任何请求")
}

// declaredLockCtx 是测试里的**显式**锁声明：走的是生产同一条通道（pipeline
// 从策略 YAML 派生锁后放进 ctx），值由用例给出，不靠任何默认值。
func declaredLockCtx(locked client.LockedParams) context.Context {
	return client.WithLockedParams(client.WithInitialCapital(context.Background(), 1_000_000), locked)
}

// TestHTTPBacktestRunner_CarriesDeclaredLockedParams 钉住锁定块（V-40.P2 · 候选 A）
// 在这一层的形状：适配器只搬运 ctx 里的声明，出网体里 locked_params 就是它，
// 且**严格三键**（core 对未知键会 400 locked_params_invalid，指纹不进 wire）。
func TestHTTPBacktestRunner_CarriesDeclaredLockedParams(t *testing.T) {
	stub, runner := newRunnerStub(t, runnerCompletedBody)

	_, err := runner.RunBacktestWithParams(
		declaredLockCtx(client.LockedParams{FillTiming: "same_close", SlippageRate: 0.0005, CommissionRate: 0.0002}),
		"expression_template", map[string]any{"signal_expr": "cs_rank(close) > 0.8"},
		[]string{"600000.SH"}, "2026-10-30", "2026-11-13",
	)
	require.NoError(t, err)
	require.Len(t, stub.reqs, 1)
	locked, ok := stub.reqs[0]["locked_params"].(map[string]any)
	require.True(t, ok, "声明了锁就必须出现在请求体里：%v", stub.reqs[0])
	assert.Equal(t, map[string]any{
		"fill_timing":     "same_close",
		"slippage_rate":   0.0005,
		"commission_rate": 0.0002,
	}, locked, "锁值必须逐项等于声明；未知键会被 core 以 locked_params_invalid 拒")
}

// TestHTTPBacktestRunner_NoLockWithoutDeclaration：没有任何声明时不得凭空拼一个
// 锁定块 —— 工具侧（backtest.run 无 YAML）与 pipeline 侧的声明面是两条路，
// 这一层只搬运，不发明。
func TestHTTPBacktestRunner_NoLockWithoutDeclaration(t *testing.T) {
	stub, runner := newRunnerStub(t, runnerCompletedBody)

	_, err := runner.RunBacktest(declaredCapitalCtx(1_000_000), "momentum", []string{"600000.SH"}, "2026-10-30", "2026-11-13")
	require.NoError(t, err)
	require.Len(t, stub.reqs, 1)
	_, hasLock := stub.reqs[0]["locked_params"]
	assert.False(t, hasLock, "没声明就不许带 locked_params：本层不代填")
}

// TestHTTPBacktestRunner_ResolutionFailureDoesNotCallCore：解析失败必须在
// 出网前就失败 —— 发出去只会换回一个看不出根因的 invalid。
func TestHTTPBacktestRunner_ResolutionFailureDoesNotCallCore(t *testing.T) {
	stub, _ := newRunnerStub(t, runnerCompletedBody)
	runner := NewHTTPBacktestRunner(
		client.NewBacktestClient(stub.url, client.WithInsecureLoopback()),
		NewStockPoolResolver(&fakeConstituentSource{err: errors.New("data-service down")}),
	)

	_, err := runner.RunBacktest(declaredCapitalCtx(1_000_000), "momentum", []string{"csi300"}, "2026-10-30", "2026-11-13")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "data-service down")
	assert.Empty(t, stub.reqs, "解析失败时不得向 core 发任何请求")
}

const runnerCompletedBody = `{"id":"bt-1","status":"completed","strategy":"expression_template",
	"start_date":"2024-01-01","end_date":"2024-06-01","sharpe_ratio":1.2,"total_return":0.1,"total_trades":9}`

// TestHTTPBacktestRunner_InvalidKeepsResult：invalid 是结果属性不是故障，
// 结果必须原样交给 pipeline（它据此判失败并展示 invalid_reasons）。
func TestHTTPBacktestRunner_InvalidKeepsResult(t *testing.T) {
	_, runner := newRunnerStub(t, `{"id":"bt-2","status":"invalid",
		"start_date":"2024-01-01","end_date":"2024-06-01",
		"invalid_reasons":["zero_trades"]}`)

	res, err := runner.RunBacktest(declaredCapitalCtx(1_000_000), "momentum", []string{"600000.SH"}, "2024-01-01", "2024-06-01")
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.Equal(t, []string{"zero_trades"}, res.InvalidReasons)
}

// TestHTTPBacktestRunner_FailedIsError：failed 必须变成 error，不能拿零值
// 结果去打分。
func TestHTTPBacktestRunner_FailedIsError(t *testing.T) {
	_, runner := newRunnerStub(t, `{"id":"bt-3","status":"failed","error":"calendar unavailable"}`)

	_, err := runner.RunBacktest(declaredCapitalCtx(1_000_000), "momentum", []string{"600000.SH"}, "2024-01-01", "2024-06-01")
	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "calendar unavailable"), "下游原因要保留: %v", err)
}

// TestHTTPBacktestRunner_WalkForwardUsesCoarseEndpoint：walk-forward 只提交
// 一次粗粒度请求，不逐窗口远程调用；隔离带随请求显式提交，自证块随响应回传。
func TestHTTPBacktestRunner_WalkForwardUsesCoarseEndpoint(t *testing.T) {
	stub, runner := newRunnerStub(t, `{"strategy_id":"expression_template","windows":[],"avg_test_sharpe":1.0,
		"leakage_control":{"purge_embargo":{"purge_days":5,"embargo_days":2,"gap_days":7,"source":"request"},
		"test_window_lock":{"locked":true,"digest":"sha256:abc","folds":3,"issuer":"core.walkforward","issued_at":"2026-12-01T00:00:00Z"},
		"oos_valid":true,"oos_status":"locked"}}`)
	wf := NewHTTPWalkForwardRunner(runner.c)

	outcome, err := wf.RunWalkForward(
		context.Background(), "expression_template", []string{"csi300"},
		"2021-01-01", "2023-12-31",
		domain.WalkForwardParams{TrainDays: intPtr(250), TestDays: intPtr(60), StepDays: intPtr(60)},
		builtin.PurgeEmbargo{PurgeDays: 5, EmbargoDays: 2},
	)
	require.NoError(t, err)
	require.NotNil(t, outcome)
	require.NotNil(t, outcome.Report)
	assert.Equal(t, "expression_template", outcome.Report.StrategyID)

	// 自证块要映射到工具层的窄类型（nil 不能被补成「默认有效」）。
	require.NotNil(t, outcome.LeakageControl)
	assert.True(t, outcome.LeakageControl.OOSValid)
	assert.Equal(t, builtin.OOSStatusLocked, outcome.LeakageControl.OOSStatus)
	assert.Equal(t, 7, outcome.LeakageControl.PurgeEmbargo.GapDays)
	assert.True(t, outcome.LeakageControl.TestWindowLock.Locked)

	require.Len(t, stub.reqs, 1, "walk-forward 必须是一次请求，不是逐窗口调用")
	body := stub.reqs[0]
	// 键名是 contracts v0.13.0 补的 json tag：snake_case。升级前序列化的是
	// Go 字段名 `TrainDays`，core 的解码 DTO 只认 `train_days`，窗口参数会被
	// 静默丢弃 —— 这里断言键名，就是在断言「参数真的到了 core」。
	wfp, ok := body["walk_forward_params"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(250), wfp["train_days"])
	assert.Equal(t, float64(60), wfp["test_days"])
	assert.Equal(t, float64(60), wfp["step_days"])
	// 隔离带是 core 必填项，键名必须是 snake_case 的 purge_embargo。
	pe, ok := body["purge_embargo"].(map[string]any)
	require.True(t, ok, "请求体缺 purge_embargo（core 会 400）: %v", body)
	assert.Equal(t, float64(5), pe["purge_days"])
	assert.Equal(t, float64(2), pe["embargo_days"])
}

// TestHTTPWalkForwardRunner_RejectionPropagatesFieldName：core 的 400 原文
// 必须一路带到工具层（点名非法项），不能被适配器概括掉。
func TestHTTPWalkForwardRunner_RejectionPropagatesFieldName(t *testing.T) {
	stub, runner := newRunnerStub(t, `{"error":"purge_days 不能为负：-1","code":"invalid_argument"}`)
	stub.status = http.StatusBadRequest
	wf := NewHTTPWalkForwardRunner(runner.c)

	_, err := wf.RunWalkForward(
		context.Background(), "expression_template", []string{"csi300"},
		"2021-01-01", "2023-12-31",
		domain.WalkForwardParams{TrainDays: intPtr(250), TestDays: intPtr(60), StepDays: intPtr(60)},
		builtin.PurgeEmbargo{PurgeDays: -1, EmbargoDays: 2},
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "purge_days 不能为负")
	assert.ErrorIs(t, err, client.ErrWalkForwardRejected)
}

// intPtr 取地址，用于三态字段（AD-5：nil = 按默认，0 = 显式给出）。
func intPtr(v int) *int { return &v }
