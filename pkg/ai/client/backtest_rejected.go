package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// core 回测闸门的三个 wire code（`tellurion:cmd/analysis/backtest_locked_params.go`）。
//
// 三者刻意分开、也在这里分开映射：修法不同 ——
//   - params_unlocked：调用方压根没声明锁（接错版本 / 忘了带）；
//   - locked_params_invalid：声明了但块本身不合规（未知键 / 缺项 / 野口径）；
//   - locked_params_drift：声明值与这次 run 实际生效值不一致 —— 这是
//     「锁被覆盖 / 配置漂移」，不是普通参数错误。
const (
	LockCodeParamsUnlocked      = "params_unlocked"
	LockCodeLockedParamsInvalid = "locked_params_invalid"
	LockCodeLockedParamsDrift   = "locked_params_drift"
)

var (
	// ErrBacktestRejected 标记「core 以 4xx 拒绝了这次请求」这个大类。
	// 三个锁定码的错误也同时满足它（见 BacktestRejectedError.Unwrap）。
	ErrBacktestRejected = errors.New("backtest rejected")
	// ErrLockedParamsMissing：core 说请求没有锁定块（400 params_unlocked）。
	ErrLockedParamsMissing = errors.New("backtest: 请求没有 locked_params（没有锁定的运行不算可复现结果）")
	// ErrLockedParamsInvalid：锁定块本身不合规（400 locked_params_invalid）。
	ErrLockedParamsInvalid = errors.New("backtest: locked_params 本身不合规（未知键 / 缺项 / 非法口径）")
	// ErrLockedParamsDrift：锁定值与本次 run 实际口径不一致（400 locked_params_drift）。
	//
	// 语义是「锁被绕过或配置漂移」，不是「这次请求参数写错了」：同一个请求重试
	// 只会重复踩线，并把根因（谁改了口径）藏起来。判据用
	// errors.Is(err, ErrLockedParamsDrift)，**不要**把这类错误放进重试循环。
	ErrLockedParamsDrift = errors.New("backtest: locked_params 与实际口径不一致（锁被覆盖或部署配置漂移）")
)

// BacktestRejectedError 是 core 以 4xx 拒绝请求时的结构化错误。
//
// 保留 HTTP 状态、code 与 core 的原因原文：三个锁定码的文案本身已经点名了
// 哪个键、锁定值与实际值，改写只会丢证据。
type BacktestRejectedError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *BacktestRejectedError) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("backtest API returned status %d: %s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("backtest API returned status %d (code=%s): %s", e.StatusCode, e.Code, e.Message)
}

// Unwrap 同时交出「具体锁定码」与「4xx 大类」两条分类线。
func (e *BacktestRejectedError) Unwrap() []error {
	switch e.Code {
	case LockCodeParamsUnlocked:
		return []error{ErrLockedParamsMissing, ErrBacktestRejected}
	case LockCodeLockedParamsInvalid:
		return []error{ErrLockedParamsInvalid, ErrBacktestRejected}
	case LockCodeLockedParamsDrift:
		return []error{ErrLockedParamsDrift, ErrBacktestRejected}
	default:
		return []error{ErrBacktestRejected}
	}
}

// Retryable 只对 5xx 为真：4xx 是调用方 / 配置侧的问题，重试同一个请求不会
// 变好。drift 尤其如此 —— 它意味着锁与实际口径已经分叉，静默重试只会把分叉
// 藏起来（这也是它必须单独成码、不能并进「参数错误」的原因）。
func (e *BacktestRejectedError) Retryable() bool { return e.StatusCode >= 500 }

// newBacktestRejectedError 解析 core 的错误体（`{"error","code"}`）并保留 state。
func newBacktestRejectedError(status int, raw []byte) *BacktestRejectedError {
	trimmed := strings.TrimSpace(string(raw))
	rejected := &BacktestRejectedError{StatusCode: status, Message: trimmed}
	if trimmed != "" {
		var payload struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		if err := json.Unmarshal([]byte(trimmed), &payload); err == nil {
			rejected.Code = payload.Code
			if payload.Error != "" {
				rejected.Message = payload.Error
			}
		}
	}
	if rejected.Message == "" {
		rejected.Message = "(响应体为空，core 未给出原因)"
	}
	return rejected
}
