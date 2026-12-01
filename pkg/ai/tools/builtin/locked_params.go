package builtin

import (
	"fmt"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	"tellurion-agent/pkg/ai/client"
	"tellurion-agent/pkg/ai/tools"
)

// requireLockedParams 从入参里取出三个测量口径，组装成 core 的锁定块。
//
// **不提供任何默认值**：缺键、类型不符、成交口径不在枚举内都直接拒绝
// （ErrInvalidArgs），让「没锁」在出网之前就暴露，而不是换回一个 400
// params_unlocked 再去猜是哪一层没带上。
func requireLockedParams(args map[string]interface{}) (client.LockedParams, error) {
	fillTiming, err := requireString(args, "fill_timing")
	if err != nil {
		return client.LockedParams{}, err
	}
	if !contracts.FillTiming(fillTiming).Valid() {
		return client.LockedParams{}, fmt.Errorf(
			"%w: field %q = %q 不是已知成交口径（want %q 或 %q）",
			tools.ErrInvalidArgs, "fill_timing", fillTiming, contracts.FillTimingNextOpen, contracts.FillTimingSameClose)
	}
	slippageRate, err := requireFloat(args, "slippage_rate")
	if err != nil {
		return client.LockedParams{}, err
	}
	commissionRate, err := requireFloat(args, "commission_rate")
	if err != nil {
		return client.LockedParams{}, err
	}
	return client.LockedParams{
		FillTiming:     fillTiming,
		SlippageRate:   slippageRate,
		CommissionRate: commissionRate,
	}, nil
}
