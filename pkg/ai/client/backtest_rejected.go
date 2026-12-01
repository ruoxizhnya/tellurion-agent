package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"tellurion-agent/pkg/ai/diag"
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

func (e *BacktestRejectedError) Error() string { return e.diagnose().Error() }

// diagnose 把 core 的拒绝折成三要素错误（E-V29-2）。
//
// 三个锁定码的 owner 刻意不同：谁的问题与修法都不一样，混成一句
// 「回测参数错误」会让真正的责任方（部署配置 / 策略声明）永远不被点名。
func (e *BacktestRejectedError) diagnose() *diag.Error {
	switch e.Code {
	case LockCodeParamsUnlocked:
		return diag.New(diag.OwnerPlatform, "client.RunBacktest",
			"回测请求体字段 locked_params",
			"core 以 400 params_unlocked 拒绝：请求没有锁定参数块（没有锁定的运行不算可复现结果）；core 原文："+e.Message,
			"在回测请求里带上本次运行的 locked_params（由策略声明 / 校验链路提供）后重跑")
	case LockCodeLockedParamsInvalid:
		return diag.New(diag.OwnerStrategy, "client.RunBacktest",
			"策略声明的字段 locked_params",
			"core 以 400 locked_params_invalid 拒绝："+e.Message,
			"按 core 的点名修正锁定块（未知键 / 缺项 / 非法口径）后重跑")
	case LockCodeLockedParamsDrift:
		return diag.New(diag.OwnerPlatform, "client.RunBacktest",
			"部署配置与策略声明的一致性（字段 locked_params）",
			"core 以 400 locked_params_drift 拒绝："+e.Message,
			"先查清是谁改了口径（部署配置 / 环境变量 / 策略声明），对齐后再重跑；不要重试同一请求")
	}
	code := e.Code
	if code == "" {
		code = "未给出"
	}
	if e.StatusCode >= 500 {
		return diag.New(diag.OwnerUpstream, "client.RunBacktest",
			fmt.Sprintf("core /api/backtest（HTTP %d，code=%s）", e.StatusCode, code),
			"上游回测服务返回失败："+e.Message,
			"确认 core 服务健康后重试本次请求；持续失败请联系平台值班（5xx 不是调用方参数问题）")
	}
	return diag.New(diag.OwnerUserInput, "client.RunBacktest",
		fmt.Sprintf("回测请求（HTTP %d，code=%s）", e.StatusCode, code),
		"core 以 4xx 拒绝："+e.Message,
		"按 core 返回的原因修正请求（策略名 / 票池 / 区间）后重跑；同一请求重试不会变好")
}

// Unwrap 同时交出「三要素」、「具体锁定码」与「4xx 大类」三条线：
// 使用者看三要素，调用方用 errors.Is 分类 —— 两者不互相取代。
func (e *BacktestRejectedError) Unwrap() []error {
	base := []error{e.diagnose()}
	switch e.Code {
	case LockCodeParamsUnlocked:
		return append(base, ErrLockedParamsMissing, ErrBacktestRejected)
	case LockCodeLockedParamsInvalid:
		return append(base, ErrLockedParamsInvalid, ErrBacktestRejected)
	case LockCodeLockedParamsDrift:
		return append(base, ErrLockedParamsDrift, ErrBacktestRejected)
	default:
		return append(base, ErrBacktestRejected)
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
