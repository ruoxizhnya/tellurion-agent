// Package skill 是原子 Skill 的契约层（v2.0 · V-40 · I-V40.P1/P5）。
//
// 定位（设计 §V-40）：Skill **不承载计算**，只声明「调用哪个已注册工具、哪些
// 参数被锁定、允许调用方改哪些输入、产物必须有哪些字段、版本坐标是什么」。
// 计算仍在代码里，执行只走 tools.Registry 这一条唯一入口（可执行载荷检测与
// 入参 schema 校验都在那里），本包不新开执行面、也不放宽任何既有闸门。
//
// **契约边界（重要）**：这里的类型是 **agent 内部契约**，不是跨仓 wire 形状。
// tellurion-contracts 里没有 SkillSpec / SkillRun；core 的回测入口也还不接受
// `locked_params`（I-V40.P2 落点在 core），analytics 也还没有 `SkillReport`
// （I-V40.P4 落点在 analytics）。因此本包不定义跨仓 JSON 语义、不假装别的仓
// 认这些字段；需要跨仓 wire 的部分挂起，条件写在 docs/TASKS.md 的
// AGENT-V2-W5-SKILL-LOCKED-PARAMS / AGENT-V2-W5-SKILL-HOST-ORCH /
// AGENT-V2-W5-SKILL-REPORT-SCHEMA 三条里。
package skill

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"

	"tellurion-agent/pkg/ai/diag"
	"tellurion-agent/pkg/ai/tools"
)

// 本包的哨兵错误。调用方用 errors.Is 分类，不要比文案。
var (
	// ErrInvalidSpec：技能声明本身不合法（缺字段、锁定与输入同名、产物 schema 坏）。
	ErrInvalidSpec = errors.New("skill: 技能声明不合法")
	// ErrInvalidRun：这次调用不满足技能契约（名字/版本不符、输入越界）。
	ErrInvalidRun = errors.New("skill: 调用不满足技能契约")
	// ErrLockedParamOverride：调用方试图覆盖锁定参数（E-V40-1 的 agent 侧腿）。
	ErrLockedParamOverride = errors.New("skill: 调用方试图覆盖锁定参数")
	// ErrOutputSchema：产物不满足声明（缺字段 / 类型不符 / 不是对象）。
	ErrOutputSchema = errors.New("skill: 产物不符合声明的 schema")
	// ErrNotReproducible：缺复现所需版本坐标（P5：版本缺失即不可复现）。
	ErrNotReproducible = errors.New("skill: 缺少复现所需的版本坐标")
)

// LockedParamError 是一次「覆盖锁定参数」的结构化拒绝记录。
//
// 同时满足两种分类：errors.Is(err, ErrLockedParamOverride) 说明「就是这条规则」，
// errors.Is(err, ErrInvalidRun) 说明「属于调用不合契约」这一大类。
type LockedParamError struct {
	Skill string
	Param string
}

func (e *LockedParamError) Error() string { return e.diagnose().Error() }

func (e *LockedParamError) diagnose() *diag.Error {
	return diag.New(diag.OwnerUserInput, "skill.composeArgs",
		fmt.Sprintf("技能 %q 的入参 %q", e.Skill, e.Param),
		"锁定参数只能由技能声明给出，调用方入参不得包含它",
		fmt.Sprintf("从调用入参里删掉 %q（锁定值由 SkillSpec.LockedParams 提供）", e.Param))
}

// Unwrap 让调用方同时按 ErrLockedParamOverride 与 ErrInvalidRun 分类；
// 三要素也挂在链上，供 diag.Validate 断言。
func (e *LockedParamError) Unwrap() []error {
	return []error{e.diagnose(), ErrLockedParamOverride, ErrInvalidRun}
}

// SkillSpec 是一个技能声明（agent 内部契约，非 wire 形状）。
//
// 字段语义：
//   - Name / Version：技能身份与版本。版本缺失即结果不可复现（P5），声明期拒绝。
//   - Tool：宿主实际执行的已注册工具名。技能**不承载计算**，只是对工具的
//     一次受约束调用。
//   - LockedParams：锁定参数（滑点、费率、WFA 切分、影子基线等）。调用方
//     不得覆盖，也不得在 Inputs 里声明同名键。
//   - Inputs：允许调用方变化的输入白名单。不在白名单的键在调用时拒绝
//     （口径复用 tools.ValidateArgs：缺必填 / 类型不符 / 未知字段都拒）。
//   - Output：产物 schema。只有 Type=="object" 且 Fields 非空时才成立；
//     **每个声明字段都必须产出**（缺字段即失败，E-V40-2）。
type SkillSpec struct {
	Name         string
	Version      string
	Description  string
	Tool         string
	LockedParams map[string]interface{}
	Inputs       []tools.Parameter
	Output       tools.OutputSchema
}

// specError 把声明期拒绝折成三要素错误（E-V29-2）：策略定义的问题、
// 点名字段、给出下一步改法。cause 保留 ErrInvalidSpec 分类。
func specError(subject, problem, remedy string) error {
	return diag.WithCause(diag.OwnerStrategy, "skill.SkillSpec.Validate",
		subject, problem, remedy, ErrInvalidSpec)
}

// Validate 校验声明的完整性。返回 nil 才可被宿主执行。
//
// 顺序固定（身份 → 执行体 → 输入 → 产物），同一份坏声明每次得到同一条
// 拒绝原因，测试与审计都能稳定断言。
func (s SkillSpec) Validate() error {
	if strings.TrimSpace(s.Name) == "" {
		return specError("字段 SkillSpec.Name",
			"技能名为空",
			"在技能声明里填 Name（snake_case，例如 momentum_backtest）")
	}
	if strings.TrimSpace(s.Version) == "" {
		return specError("字段 SkillSpec.Version",
			fmt.Sprintf("技能 %q 缺少 Version（版本缺失则结果不可复现）", s.Name),
			"按语义化版本填写 Version（例如 1.0.0）")
	}
	if strings.TrimSpace(s.Tool) == "" {
		return specError("字段 SkillSpec.Tool",
			fmt.Sprintf("技能 %q 没有声明执行工具 Tool", s.Name),
			"填上已注册且非 admin 级的工具名（副作用分级见 pkg/ai/tools 的 sideeffect 表）")
	}
	// 未登记的工具按 tools.Classify 的 fail-closed 口径本身就是 admin 级：
	// 技能不得把「没人审计过的工具名」包装成可执行能力。
	if se := tools.Classify(s.Tool); se == tools.SideEffectAdmin {
		return specError("字段 SkillSpec.Tool",
			fmt.Sprintf("技能 %q 绑定的工具 %q 是 %s 级（未审计或管理级工具不得作为技能执行体）",
				s.Name, s.Tool, se),
			"换成已审计的非 admin 工具，或先为该工具补副作用分级并完成审计")
	}

	locked := make(map[string]struct{}, len(s.LockedParams))
	for key, value := range s.LockedParams {
		if strings.TrimSpace(key) == "" {
			return specError("字段 SkillSpec.LockedParams",
				fmt.Sprintf("技能 %q 的锁定参数里有空键", s.Name),
				"删掉空键或改成明确的参数名")
		}
		if value == nil {
			return specError(fmt.Sprintf("字段 SkillSpec.LockedParams.%s", key),
				fmt.Sprintf("技能 %q 的锁定参数 %q 取值为 nil（锁定必须有确定取值）", s.Name, key),
				fmt.Sprintf("为 %q 给出确定的锁定值（例如 slippage_rate: 0.001）", key))
		}
		locked[key] = struct{}{}
	}

	seen := make(map[string]struct{}, len(s.Inputs))
	for _, input := range s.Inputs {
		if strings.TrimSpace(input.Name) == "" {
			return specError("字段 SkillSpec.Inputs",
				fmt.Sprintf("技能 %q 的输入声明里有空名", s.Name),
				"为每个输入填 Name")
		}
		if _, dup := seen[input.Name]; dup {
			return specError(fmt.Sprintf("字段 SkillSpec.Inputs.%s", input.Name),
				fmt.Sprintf("技能 %q 的输入 %q 重复声明", s.Name, input.Name),
				"删掉重复的输入声明")
		}
		seen[input.Name] = struct{}{}
		if _, isLocked := locked[input.Name]; isLocked {
			return specError(fmt.Sprintf("字段 SkillSpec.Inputs.%s", input.Name),
				fmt.Sprintf("技能 %q 的输入 %q 与锁定参数同名 —— 锁定参数不允许被声明成可变输入",
					s.Name, input.Name),
				fmt.Sprintf("把输入 %q 改名，或从 LockedParams 里移除该键", input.Name))
		}
		if !tools.KnownParamType(input.Type) {
			return specError(fmt.Sprintf("字段 SkillSpec.Inputs.%s.Type", input.Name),
				fmt.Sprintf("技能 %q 的输入 %q 声明了不支持的 schema 类型 %q",
					s.Name, input.Name, input.Type),
				"改用 tools 支持的 5 种类型：string/[]string/float/int/bool")
		}
	}

	if s.Output.Type != "object" {
		return specError("字段 SkillSpec.Output.Type",
			fmt.Sprintf("技能 %q 的产物 schema 必须是 object（收到 %q）", s.Name, s.Output.Type),
			`把 Output.Type 改成 "object"，并在 Output.Fields 里声明产物字段`)
	}
	if len(s.Output.Fields) == 0 {
		return specError("字段 SkillSpec.Output.Fields",
			fmt.Sprintf("技能 %q 没有声明任何产物字段 —— 「产物缺字段即失败」无从判定", s.Name),
			"至少声明一个产物字段（Name + Type）")
	}
	fields := make(map[string]struct{}, len(s.Output.Fields))
	for _, field := range s.Output.Fields {
		if strings.TrimSpace(field.Name) == "" {
			return specError("字段 SkillSpec.Output.Fields",
				fmt.Sprintf("技能 %q 的产物字段有空名", s.Name),
				"为每个产物字段填 Name")
		}
		if _, dup := fields[field.Name]; dup {
			return specError(fmt.Sprintf("字段 SkillSpec.Output.Fields.%s", field.Name),
				fmt.Sprintf("技能 %q 的产物字段 %q 重复声明", s.Name, field.Name),
				"删掉重复的产物字段声明")
		}
		fields[field.Name] = struct{}{}
		if !knownOutputTypes[field.Type] {
			return specError(fmt.Sprintf("字段 SkillSpec.Output.Fields.%s.Type", field.Name),
				fmt.Sprintf("技能 %q 的产物字段 %q 声明了不支持的类型 %q",
					s.Name, field.Name, field.Type),
				"改用 string/float/number/int/bool/[]string/array/object 之一")
		}
	}
	return nil
}

// composeArgs 合成一次调用的实际入参：锁定参数 ⊕ 允许变化的输入。
//
// 输入与锁定同名在这里再拦一次（声明期已拦）：宿主是唯一执行入口，不能假定
// 调用方先跑过 Validate。
func (s SkillSpec) composeArgs(inputs map[string]interface{}) (map[string]interface{}, error) {
	args := make(map[string]interface{}, len(s.LockedParams)+len(inputs))
	for key, value := range s.LockedParams {
		args[key] = value
	}
	keys := make([]string, 0, len(inputs))
	for key := range inputs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, isLocked := s.LockedParams[key]; isLocked {
			return nil, &LockedParamError{Skill: s.Name, Param: key}
		}
		args[key] = inputs[key]
	}
	return args, nil
}

// validateOutput 校验产物满足声明。所有声明字段都必填。
//
// 产物是执行体（工具 / 上游服务）交回来的，owner 记上游服务：
// 让调用方去改产物是找不到人的。
func (s SkillSpec) validateOutput(output map[string]interface{}) error {
	for _, field := range s.Output.Fields {
		value, present := output[field.Name]
		if !present || value == nil {
			return diag.WithCause(diag.OwnerUpstream, "skill.validateOutput",
				fmt.Sprintf("技能 %q 的产物字段 %q", s.Name, field.Name),
				fmt.Sprintf("产物缺少字段（声明类型 %s）", field.Type),
				fmt.Sprintf("让执行体在产物里补上字段 %q（类型 %s）后重试", field.Name, field.Type),
				ErrOutputSchema)
		}
		if !matchesOutputType(field.Type, value) {
			return diag.WithCause(diag.OwnerUpstream, "skill.validateOutput",
				fmt.Sprintf("技能 %q 的产物字段 %q", s.Name, field.Name),
				fmt.Sprintf("产物字段类型不符（声明 %s，收到 %s）", field.Type, describeValue(value)),
				fmt.Sprintf("让执行体按声明类型 %s 返回字段 %q 后重试", field.Type, field.Name),
				ErrOutputSchema)
		}
	}
	return nil
}

// knownOutputTypes 是产物字段允许的类型集合。
//
// 与入参类型（tools 的 string/[]string/float/int/bool）不共用一份清单：产物
// 是「读回来校验」的，多两类容器形态（array / object），但同样拒绝未知名 ——
// 声明了一个没人会校验的类型等于没有声明。
var knownOutputTypes = map[string]bool{
	"string":   true,
	"float":    true,
	"number":   true,
	"int":      true,
	"bool":     true,
	"[]string": true,
	"array":    true,
	"object":   true,
}

// matchesOutputType 按**值**判断是否符合声明的产物类型。
//
// 数字的宽容度与 tools.ValidateArgs 一致：JSON 只有 number 一种，进程内可能
// 是 int；int 额外要求没有小数部分。
func matchesOutputType(declared string, v interface{}) bool {
	switch declared {
	case "string":
		_, ok := v.(string)
		return ok
	case "bool":
		_, ok := v.(bool)
		return ok
	case "float", "number":
		_, ok := numericValue(v)
		return ok
	case "int":
		n, ok := numericValue(v)
		return ok && n == math.Trunc(n)
	case "[]string":
		switch items := v.(type) {
		case []string:
			return true
		case []interface{}:
			for _, item := range items {
				if _, ok := item.(string); !ok {
					return false
				}
			}
			return true
		default:
			return false
		}
	case "array":
		if v == nil {
			return false
		}
		kind := reflect.ValueOf(v).Kind()
		return kind == reflect.Slice || kind == reflect.Array
	case "object":
		_, ok := v.(map[string]interface{})
		return ok
	default:
		return false
	}
}

// numericValue 把 JSON / 进程内的数字统一成 float64。
func numericValue(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		if err != nil {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

// describeValue 渲染「收到什么」：只报种类不报内容，违规记录可安全进日志。
func describeValue(v interface{}) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "bool"
	case float64, float32, int, int32, int64, json.Number:
		return "number"
	case []string:
		return "[]string"
	case []interface{}:
		return "[]interface{}"
	case map[string]interface{}:
		return "object"
	default:
		return fmt.Sprintf("%T", v)
	}
}

// normalizeOutput 把执行结果规整成 map[string]interface{}（产物校验与摘要的
// 共同形状）。
//
// 走一次 JSON 往返而不是反射：工具返回的是任意 JSON 可序列化值（结构体 /
// map / 切片），JSON 形状才是「产物」的真实边界；结构体字段名与 omitempty
// 语义也与调用方读到的一致。
func normalizeOutput(raw interface{}) (map[string]interface{}, error) {
	payload, err := json.Marshal(raw)
	if err != nil {
		return nil, diag.WithCause(diag.OwnerUpstream, "skill.normalizeOutput",
			"技能执行结果",
			fmt.Sprintf("执行结果无法序列化成 JSON（%v）", err),
			"让执行体返回可 JSON 序列化的产物对象后重试",
			ErrOutputSchema)
	}
	var output map[string]interface{}
	if err := json.Unmarshal(payload, &output); err != nil {
		return nil, diag.WithCause(diag.OwnerUpstream, "skill.normalizeOutput",
			"技能执行结果",
			fmt.Sprintf("执行结果不是 JSON 对象（收到 %T）", raw),
			"让执行体返回 JSON 对象作为产物后重试",
			ErrOutputSchema)
	}
	if output == nil {
		return nil, diag.WithCause(diag.OwnerUpstream, "skill.normalizeOutput",
			"技能执行结果",
			"执行结果是 null，不是产物对象",
			"让执行体返回非 null 的 JSON 对象后重试",
			ErrOutputSchema)
	}
	return output, nil
}
