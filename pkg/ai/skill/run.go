package skill

import (
	"fmt"
	"sort"
	"strings"

	"tellurion-agent/pkg/ai/tools"
)

// SkillRun 是一次技能调用的描述（agent 内部契约，非 wire 形状）。
//
// 它只承载**允许变化**的部分：技能名/版本（定位声明）、运行坐标（审计与复现）、
// 允许变化的输入、以及产出所依赖的数据与模型版本。锁定参数不在这里 ——
// 调用方根本不该有机会携带它们（携带即拒绝，见 LockedParamError）。
type SkillRun struct {
	// SkillName / SkillVersion 必须与声明一致：结果与版本绑定，不允许「用旧
	// 版本的声明跑新版本」这种混搭。
	SkillName    string
	SkillVersion string
	// RunID 是审计与排障的坐标（一次调用一行）。
	RunID string
	// Inputs 只承载声明里允许变化的输入。
	Inputs map[string]interface{}
	// ModelVersion 是产出所依赖的模型/策略制品版本，P5 的复现坐标之一。
	// 缺失即不可复现，调用被拒绝（不是记一个空值继续跑）。
	ModelVersion string
	// DataVersion 是消费的数据版本；可为空 —— 空表示「未登记」，审计如实
	// 记录空值，不伪装成某个版本。
	DataVersion string
}

// validateAgainst 校验一次调用是否满足声明。
//
// 顺序：身份 → 运行坐标 → 复现坐标 → 锁定参数 → 输入白名单。锁定参数先于
// 输入 schema 判：否则「覆盖锁定参数」会被报成一句含糊的「未知字段」，把最
// 该点名的拒绝原因藏起来。
func (r SkillRun) validateAgainst(spec SkillSpec) error {
	if r.SkillName != spec.Name {
		return fmt.Errorf("%w：调用的技能名 %q 与声明 %q 不一致", ErrInvalidRun, r.SkillName, spec.Name)
	}
	if r.SkillVersion != spec.Version {
		return fmt.Errorf(
			"%w：调用的技能版本 %q 与声明 %q 不一致（结果与版本绑定，不允许混搭）",
			ErrInvalidRun, r.SkillVersion, spec.Version)
	}
	if strings.TrimSpace(r.RunID) == "" {
		return fmt.Errorf("%w：调用缺少 RunID（审计与排障坐标）", ErrInvalidRun)
	}
	if strings.TrimSpace(r.ModelVersion) == "" {
		return fmt.Errorf("%w：技能 %q 的调用缺少 ModelVersion（版本缺失即不可复现）",
			ErrNotReproducible, spec.Name)
	}

	keys := make([]string, 0, len(spec.LockedParams))
	for key := range spec.LockedParams {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, ok := r.Inputs[key]; ok {
			return &LockedParamError{Skill: spec.Name, Param: key}
		}
	}

	if err := tools.ValidateArgs(spec.Name, spec.Inputs, r.Inputs); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidRun, err)
	}
	return nil
}
