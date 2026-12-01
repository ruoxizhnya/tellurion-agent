package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai/client"
)

// V-40.P2 校验腿的判据：L3/L4 的校验回测必须带锁，锁值只能来自被校验对象的
// 声明（这里是 ValidateWithDeclaration 的 declaration 参数）。
//
// 三种情形各自钉住：
//  1. 有声明 → 请求体带 locked_params，三键逐项相等；
//  2. 没声明 → **不发请求**，结论「无法校验」进报告并点名缺失键；
//  3. drift → 分类 drift、不可重试。

func lockedDeclaration() map[string]interface{} {
	return map[string]interface{}{
		"fill_timing":     "next_open",
		"slippage_rate":   0.001,
		"commission_rate": 0.0003,
	}
}

// declaredCapitalCtx 是测试里的**显式**本金声明（AD-3 起 core 必填）：
// 走生产同一条通道（client.WithInitialCapital），用例自己给值，不靠默认值。
func declaredCapitalCtx(capital float64) context.Context {
	return client.WithInitialCapital(context.Background(), capital)
}

func assertDeclarationOnWire(t *testing.T, got *client.LockedParams) {
	t.Helper()
	require.NotNil(t, got, "校验回测请求体必须带 locked_params")
	assert.Equal(t, "next_open", got.FillTiming)
	assert.Equal(t, 0.001, got.SlippageRate)
	assert.Equal(t, 0.0003, got.CommissionRate)
}

// lockedBacktestServer 是 core 回测入口的测试替身：记下请求次数与最后一次
// 请求体，专用响应体/状态码由用例指定。
type lockedBacktestServer struct {
	mu     sync.Mutex
	calls  int
	last   client.BacktestRequest
	status int
	body   string
}

func newLockedBacktestServer(t *testing.T, status int, body string) (*lockedBacktestServer, *client.BacktestClient) {
	t.Helper()
	s := &lockedBacktestServer{status: status, body: body}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.calls++
		var req client.BacktestRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		s.last = req
		s.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		code := s.status
		if code == 0 {
			code = http.StatusOK
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(s.body))
	}))
	t.Cleanup(srv.Close)
	return s, client.NewBacktestClient(srv.URL, client.WithInsecureLoopback())
}

func (s *lockedBacktestServer) Calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func (s *lockedBacktestServer) Last() client.BacktestRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

// newL3Agent 装配一个能跑到回测的校验器：L1 用 stub 判定器、L2 用固定样本，
// L3 用给定 client。
func newL3Agent(t *testing.T, bt *client.BacktestClient) *ValidateAgent {
	t.Helper()
	agent, _ := newL1Agent(t)
	agent.btClient = bt
	agent.SetFactorSampler(&stubSampler{values: map[string][]float64{"000001.SZ": {1, 2, 3}}})
	return agent
}

// ---- 情形 1：有声明 → 请求体带锁，三键逐项相等 ----

func TestValidate_L3LockedParamsCarried(t *testing.T) {
	srv, bt := newLockedBacktestServer(t, 0,
		`{"id":"bt-1","status":"completed","sharpe_ratio":1.2,"total_return":0.1}`)
	agent := newL3Agent(t, bt)

	result, err := agent.ValidateWithDeclaration(
		declaredCapitalCtx(1_000_000), "ts_mean(close, 5)", L3StandardBacktest, lockedDeclaration())
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, 1, srv.Calls(), "有声明时 L3 应恰好发一次回测")
	assertDeclarationOnWire(t, srv.Last().LockedParams)

	assert.Equal(t, LockStatusLocked, result.LockStatus)
	require.NotNil(t, result.LockedParams)
	assert.Equal(t, client.LockedParams{
		FillTiming:     "next_open",
		SlippageRate:   0.001,
		CommissionRate: 0.0003,
	}, *result.LockedParams, "报告里的锁必须就是下发的那份声明值")
	assert.Empty(t, result.LockIssues)
	assert.True(t, result.Passed, "带锁且回测 completed 的校验应通过：errors=%v", result.Errors)
}

// ---- 情形 2：没声明 → 不发请求，结论「无法校验」进报告 ----

func TestValidate_L3LockedParamsUnverifiable(t *testing.T) {
	t.Run("完全没声明", func(t *testing.T) {
		srv, bt := newLockedBacktestServer(t, 0, `{"id":"bt-1","status":"completed","sharpe_ratio":1.2}`)
		agent := newL3Agent(t, bt)

		result, err := agent.ValidateWithDeclaration(
			declaredCapitalCtx(1_000_000), "ts_mean(close, 5)", L3StandardBacktest, nil)
		require.NoError(t, err)
		require.NotNil(t, result)

		assert.Zero(t, srv.Calls(), "没有锁定声明时不得发出回测请求")
		assert.Equal(t, LockStatusUnverifiable, result.LockStatus)
		assert.Nil(t, result.LockedParams)
		assert.False(t, result.Passed)

		joined := strings.Join(result.Errors, "\n")
		assert.Contains(t, joined, "无法校验：策略未声明锁定口径")
		for _, key := range RequiredLockedParamKeys {
			assert.Contains(t, joined, key, "缺项必须点名 %s", key)
		}
		assert.Empty(t, result.Warnings, "这是校验结论，不是一条可忽略的 warning")
	})

	t.Run("只声明了一部分", func(t *testing.T) {
		srv, bt := newLockedBacktestServer(t, 0, `{"id":"bt-1","status":"completed","sharpe_ratio":1.2}`)
		agent := newL3Agent(t, bt)

		result, err := agent.ValidateWithDeclaration(
			declaredCapitalCtx(1_000_000), "ts_mean(close, 5)", L3StandardBacktest,
			map[string]interface{}{"fill_timing": "next_open"})
		require.NoError(t, err)

		assert.Zero(t, srv.Calls(), "声明不完整同样不得发请求")
		assert.Equal(t, LockStatusUnverifiable, result.LockStatus)
		assert.Contains(t, strings.Join(result.LockIssues, "\n"), "slippage_rate")
		assert.Contains(t, strings.Join(result.LockIssues, "\n"), "commission_rate")
		assert.NotContains(t, strings.Join(result.LockIssues, "\n"), "fill_timing",
			"已声明且取值合规的键不该被点名")
	})
}

// ---- 情形 3：drift → 分类 drift、不可重试 ----

func TestValidate_L3LockedParamsDriftNotRetried(t *testing.T) {
	srv, bt := newLockedBacktestServer(t, http.StatusBadRequest,
		`{"error":"locked_params_drift: fill_timing 声明 next_open，实际 same_close","code":"locked_params_drift"}`)

	result := &ValidationResult{
		Level:             L3StandardBacktest,
		Formula:           "ts_mean(close, 5)",
		Errors:            []string{},
		Warnings:          []string{},
		lockedDeclaration: lockedDeclaration(),
	}
	agent := newL3Agent(t, bt)

	err := agent.validateL3(declaredCapitalCtx(1_000_000), result)
	require.Error(t, err, "drift 必须作为错误返回，不能静默吞掉")
	assert.True(t, errors.Is(err, client.ErrLockedParamsDrift), "必须能按 drift 分类：%v", err)
	assert.Equal(t, 1, srv.Calls(), "drift 不允许重试同一个请求")
	assert.False(t, (&client.BacktestRejectedError{StatusCode: http.StatusBadRequest}).Retryable())

	assert.Equal(t, LockStatusDrift, result.LockStatus)
	assert.False(t, result.Passed)
	assert.Contains(t, strings.Join(result.Errors, "\n"), "锁定口径漂移")
	assert.Contains(t, strings.Join(result.Errors, "\n"), "不可重试")
	assert.Empty(t, result.Warnings)

	// 走完整入口时 Passed 也必须为 false（Errors 非空）。
	full, err := agent.ValidateWithDeclaration(
		declaredCapitalCtx(1_000_000), "ts_mean(close, 5)", L3StandardBacktest, lockedDeclaration())
	require.NoError(t, err)
	assert.False(t, full.Passed, "drift 的校验结论不能是 passed")
	assert.Equal(t, 2, srv.Calls(), "第二次调用同样只发一次请求")
}

// ---- L4：walk-forward 每个窗口都必须带锁 ----

type fakeLockedRunner struct {
	mu     sync.Mutex
	calls  int
	locks  []client.LockedParams
	err    error
	sharpe float64
}

func (f *fakeLockedRunner) RunBacktest(_ context.Context, _ string, _ []string, _, _ string) (BacktestMetrics, error) {
	return BacktestMetrics{}, errors.New("L4 不得走无锁 RunBacktest（V-40.P2）")
}

func (f *fakeLockedRunner) RunBacktestWithLockedParams(
	_ context.Context, _ string, _ []string, _, _ string, locked client.LockedParams,
) (BacktestMetrics, error) {
	f.mu.Lock()
	f.calls++
	f.locks = append(f.locks, locked)
	f.mu.Unlock()
	if f.err != nil {
		return BacktestMetrics{}, f.err
	}
	return BacktestMetrics{Sharpe: f.sharpe, Return: 0.1}, nil
}

func (f *fakeLockedRunner) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeLockedRunner) Locks() []client.LockedParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]client.LockedParams(nil), f.locks...)
}

func newL4Agent(t *testing.T, runner BacktestRunner) *ValidateAgent {
	t.Helper()
	agent, _ := newL1Agent(t)
	agent.SetFactorSampler(&stubSampler{values: map[string][]float64{"000001.SZ": {1, 2, 3}}})
	agent.SetBacktestRunner(runner)
	return agent
}

func TestValidate_L4LockedParamsCarried(t *testing.T) {
	runner := &fakeLockedRunner{sharpe: 0.8}
	agent := newL4Agent(t, runner)

	result, err := agent.ValidateWithDeclaration(
		declaredCapitalCtx(1_000_000), "ts_mean(close, 5)", L4WalkForward, lockedDeclaration())
	require.NoError(t, err)
	require.NotNil(t, result)

	locks := runner.Locks()
	require.NotEmpty(t, locks, "walk-forward 的每个窗口都必须走带锁入口")
	for i, got := range locks {
		assert.Equal(t, client.LockedParams{
			FillTiming:     "next_open",
			SlippageRate:   0.001,
			CommissionRate: 0.0003,
		}, got, "第 %d 个窗口下发的锁必须逐项等于声明值", i)
	}
	assert.Equal(t, LockStatusLocked, result.LockStatus)
	assert.True(t, result.Passed, "带锁且无漂移的 walk-forward 应通过：errors=%v", result.Errors)
}

func TestValidate_L4LockedParamsUnverifiable(t *testing.T) {
	runner := &fakeLockedRunner{sharpe: 0.8}
	agent := newL4Agent(t, runner)

	result, err := agent.ValidateWithDeclaration(
		declaredCapitalCtx(1_000_000), "ts_mean(close, 5)", L4WalkForward, nil)
	require.NoError(t, err)

	assert.Zero(t, runner.Calls(), "没有锁定声明时不得发起 walk-forward 回测")
	assert.Equal(t, LockStatusUnverifiable, result.LockStatus)
	assert.False(t, result.Passed)
	assert.Contains(t, strings.Join(result.Errors, "\n"), "无法校验：策略未声明锁定口径")
}

func TestValidate_L4LockedParamsDriftNotRetried(t *testing.T) {
	runner := &fakeLockedRunner{
		err: fmt.Errorf("core 拒绝：%w", client.ErrLockedParamsDrift),
	}
	agent := newL4Agent(t, runner)

	result, err := agent.ValidateWithDeclaration(
		declaredCapitalCtx(1_000_000), "ts_mean(close, 5)", L4WalkForward, lockedDeclaration())
	require.NoError(t, err)

	assert.Equal(t, 1, runner.Calls(), "drift 后不得再打下一个窗口（runErr 粘性 + 分类 drift）")
	assert.Equal(t, LockStatusDrift, result.LockStatus)
	assert.False(t, result.Passed)
	assert.Contains(t, strings.Join(result.Errors, "\n"), "锁定口径漂移")
}

// 只实现 BacktestRunner 的执行体发不出锁：L4 必须 fail-closed，而不是发裸请求。
type unlockedRunner struct{ calls int }

func (r *unlockedRunner) RunBacktest(_ context.Context, _ string, _ []string, _, _ string) (BacktestMetrics, error) {
	r.calls++
	return BacktestMetrics{Sharpe: 1}, nil
}

func TestValidate_L4LockedParamsUnsupportedRunnerFailsClosed(t *testing.T) {
	runner := &unlockedRunner{}
	agent := newL4Agent(t, runner)

	result, err := agent.ValidateWithDeclaration(
		declaredCapitalCtx(1_000_000), "ts_mean(close, 5)", L4WalkForward, lockedDeclaration())
	require.NoError(t, err)

	assert.Zero(t, runner.calls, "不能退化成无锁调用")
	assert.False(t, result.Passed)
	assert.Contains(t, strings.Join(result.Errors, "\n"), "不支持 RunBacktestWithLockedParams")
}
