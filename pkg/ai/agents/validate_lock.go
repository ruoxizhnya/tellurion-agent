package agents

import (
	"encoding/json"
	"fmt"
	"math"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	"tellurion-agent/pkg/ai/client"
)

// V-40.P2 校验腿：L3/L4 校验回测的锁定口径。
//
// 锁值的唯一来源是**被校验对象的声明**（策略产物 / `skill.SkillSpec.LockedParams`）。
// 本包既不提供默认值，也不从部署配置里猜一份：校验器自己编一个锁，等于让
// 「锁定」变成一句没人对账的自述，还会把「策略根本没声明测量口径」这件事藏起来。
const (
	// LockStatusLocked：声明齐全，请求真的带上了 locked_params。
	LockStatusLocked = "locked"
	// LockStatusUnverifiable：声明缺失/不合规（或 core 拒了这份锁）——没发请求，
	// 结论进 LockIssues 与 Errors，属于校验报告，不是工具错误。
	LockStatusUnverifiable = "unverifiable"
	// LockStatusDrift：core 报声明值与实际生效值不一致（锁被覆盖 / 部署漂移），
	// 不可重试。
	LockStatusDrift = "drift"
)

// RequiredLockedParamKeys 是 core 回测闸门点名的三个必填键。
// 顺序固定：报告的缺项按它点名，测试与审计能稳定断言。
var RequiredLockedParamKeys = []string{"fill_timing", "slippage_rate", "commission_rate"}

// resolveLockDeclaration 把「被校验对象的声明」翻译成 core 的锁定块。
//
// issues 非空表示这份声明不足以构成一份可校验的锁（缺键 / 取值不合规），
// 调用方据此**不发请求**：发出去只会换回 400 `params_unlocked` 或
// `locked_params_invalid`，把「策略没声明口径」记成「core 拒绝了一次运行」。
func resolveLockDeclaration(declaration map[string]interface{}) (*client.LockedParams, []string) {
	issues := make([]string, 0, len(RequiredLockedParamKeys))
	locked := &client.LockedParams{}

	raw, ok := declaration["fill_timing"]
	switch {
	case !ok:
		issues = append(issues, "fill_timing（未声明）")
	case !isString(raw):
		issues = append(issues, fmt.Sprintf("fill_timing（取值 %v 不是字符串）", raw))
	default:
		timing := raw.(string)
		if !contracts.FillTiming(timing).Valid() {
			issues = append(issues, fmt.Sprintf(
				"fill_timing（取值 %q 不是已知成交口径，want %q 或 %q）",
				timing, contracts.FillTimingNextOpen, contracts.FillTimingSameClose))
		} else {
			locked.FillTiming = timing
		}
	}

	slippage, ok := floatFromDeclaration(declaration, "slippage_rate", &issues)
	if ok {
		locked.SlippageRate = slippage
	}
	commission, ok := floatFromDeclaration(declaration, "commission_rate", &issues)
	if ok {
		locked.CommissionRate = commission
	}

	if len(issues) > 0 {
		return nil, issues
	}
	return locked, nil
}

// floatFromDeclaration 取一个数值型锁定值。缺键、类型不符、NaN/Inf 都记进
// issues（锁必须是确定取值，NaN 不正是一份确定的声明）。
func floatFromDeclaration(declaration map[string]interface{}, key string, issues *[]string) (float64, bool) {
	raw, ok := declaration[key]
	if !ok {
		*issues = append(*issues, key+"（未声明）")
		return 0, false
	}
	var value float64
	switch v := raw.(type) {
	case float64:
		value = v
	case float32:
		value = float64(v)
	case int:
		value = float64(v)
	case int64:
		value = float64(v)
	case json.Number:
		parsed, err := v.Float64()
		if err != nil {
			*issues = append(*issues, fmt.Sprintf("%s（取值 %q 不是数值）", key, v.String()))
			return 0, false
		}
		value = parsed
	default:
		*issues = append(*issues, fmt.Sprintf("%s（取值 %v 不是数值）", key, raw))
		return 0, false
	}
	if math.IsNaN(value) || math.IsInf(value, 0) {
		*issues = append(*issues, fmt.Sprintf("%s（取值 %v 不是有限数值）", key, value))
		return 0, false
	}
	return value, true
}

func isString(v interface{}) bool {
	_, ok := v.(string)
	return ok
}
