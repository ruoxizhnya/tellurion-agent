package builtin

import "tellurion-agent/pkg/ai/tools"

// 出网声明来源（ADR-0004）：工具把它依赖的 runner / client 的目标折成
// 自己的声明。声明在工具侧——不是调用方传参，也不是装配方另给一份。

// networkTargetsSource 是「能报出自己会连哪里」的依赖。
type networkTargetsSource interface {
	NetworkTargets() []tools.NetworkTarget
}

// networkTargetsOf 取依赖的出网声明；依赖报不出目标就返回空，
// 工具因此「什么都没声明」，运行期一律被拒（fail-closed）。
func networkTargetsOf(dep interface{}) []tools.NetworkTarget {
	if src, ok := dep.(networkTargetsSource); ok {
		return src.NetworkTargets()
	}
	return nil
}
