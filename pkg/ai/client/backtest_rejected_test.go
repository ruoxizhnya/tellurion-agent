package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRunBacktest_LockedParamsRejections 钉住三个 wire code 的分类：
// 报错必须能按 code 分流（drift ≠ 普通参数错误），且都不可重试。
func TestRunBacktest_LockedParamsRejections(t *testing.T) {
	cases := []struct {
		name  string
		code  string
		want  error
		other []error
	}{
		{
			name:  "params_unlocked",
			code:  LockCodeParamsUnlocked,
			want:  ErrLockedParamsMissing,
			other: []error{ErrLockedParamsInvalid, ErrLockedParamsDrift},
		},
		{
			name:  "locked_params_invalid",
			code:  LockCodeLockedParamsInvalid,
			want:  ErrLockedParamsInvalid,
			other: []error{ErrLockedParamsMissing, ErrLockedParamsDrift},
		},
		{
			name:  "locked_params_drift",
			code:  LockCodeLockedParamsDrift,
			want:  ErrLockedParamsDrift,
			other: []error{ErrLockedParamsMissing, ErrLockedParamsInvalid},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{
					"error": "backtest refused: " + c.code + " demo",
					"code":  c.code,
				})
			}))
			defer srv.Close()

			cl := NewBacktestClient(srv.URL, WithInsecureLoopback())
			_, err := cl.RunBacktest(context.Background(), BacktestRequest{
				Strategy:       "momentum",
				InitialCapital: testCapital,
				LockedParams:   &LockedParams{FillTiming: "next_open", SlippageRate: 0.001, CommissionRate: 0.0003},
			})
			require.Error(t, err)

			assert.True(t, errors.Is(err, c.want), "必须能按具体 code 分类：%v", err)
			assert.True(t, errors.Is(err, ErrBacktestRejected), "也要能按 4xx 大类分类：%v", err)
			for _, other := range c.other {
				assert.False(t, errors.Is(err, other), "不该与别的锁定码混淆：%v", err)
			}
			assert.False(t, errors.Is(err, ErrBacktestFailed), "4xx 不是「core 判定 run 失败」：%v", err)

			var rejected *BacktestRejectedError
			require.True(t, errors.As(err, &rejected))
			assert.Equal(t, http.StatusBadRequest, rejected.StatusCode)
			assert.Equal(t, c.code, rejected.Code)
			assert.Contains(t, err.Error(), "demo", "core 的原因原文要原样带出")
			assert.False(t, rejected.Retryable(), "4xx 不可重试；drift 尤其不能被静默重试")
		})
	}
}

// TestRunBacktest_SendsLockedParams 证明锁块真的上了 wire（而不是只在结构体里）。
func TestRunBacktest_SendsLockedParams(t *testing.T) {
	var got map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		require.NoError(t, json.Unmarshal(body, &got))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "completed", "total_trades": 1})
	}))
	defer srv.Close()

	cl := NewBacktestClient(srv.URL, WithInsecureLoopback())
	_, err := cl.RunBacktest(context.Background(), BacktestRequest{
		Strategy:       "momentum",
		InitialCapital: testCapital,
		LockedParams:   &LockedParams{FillTiming: "same_close", SlippageRate: 0, CommissionRate: 0.0003},
	})
	require.NoError(t, err)

	block, ok := got["locked_params"].(map[string]interface{})
	require.True(t, ok, "请求体必须带 locked_params：%v", got)
	assert.Equal(t, "same_close", block["fill_timing"])
	assert.Equal(t, 0.0, block["slippage_rate"], "零成本口径是合法锁定值，不能被 omitempty 吞掉")
	assert.Equal(t, 0.0003, block["commission_rate"])
}

// TestRunBacktest_UnknownRejectionCode 钉住「不认识的 code 不猜语义」：
// 只落到 4xx 大类，不冒充任何一个锁定码。
func TestRunBacktest_UnknownRejectionCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"strategy not found","code":"strategy_missing"}`))
	}))
	defer srv.Close()

	cl := NewBacktestClient(srv.URL, WithInsecureLoopback())
	_, err := cl.RunBacktest(context.Background(), BacktestRequest{Strategy: "nope", InitialCapital: testCapital})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrBacktestRejected))
	assert.False(t, errors.Is(err, ErrLockedParamsMissing))
	assert.False(t, errors.Is(err, ErrLockedParamsInvalid))
	assert.False(t, errors.Is(err, ErrLockedParamsDrift))
}

// TestRunBacktest_ServerErrorIsRetryable 保证 5xx 没有被一刀切成不可重试。
func TestRunBacktest_ServerErrorIsRetryable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"error":"upstream down"}`))
	}))
	defer srv.Close()

	cl := NewBacktestClient(srv.URL, WithInsecureLoopback())
	_, err := cl.RunBacktest(context.Background(), BacktestRequest{Strategy: "momentum", InitialCapital: testCapital})
	require.Error(t, err)

	var rejected *BacktestRejectedError
	require.True(t, errors.As(err, &rejected))
	assert.True(t, rejected.Retryable(), "5xx 是瞬时的，可以重试")
	assert.False(t, errors.Is(err, ErrLockedParamsDrift))
}
