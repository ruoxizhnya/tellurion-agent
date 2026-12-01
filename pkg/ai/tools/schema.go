package tools

import (
	"encoding/json"
	"fmt"
	"sort"

	"tellurion-agent/pkg/ai/diag"
)

// 入参 schema 校验（V-39.P2 / E-V39-2）。
//
// 为什么放在 Registry.Execute：注册表是**唯一的执行入口**（HTTP handler、
// MCP Server、将来的 loop 都走这里）。校验写在各 Tool 内部意味着「加一个
// Tool 就要记得写一遍」，漏写就是静默放行；放在入口则是加 Tool 自动获得
// 校验，且拒绝时机在 Execute 之前——非法入参不会落到副作用上。
//
// 校验口径是拒绝式（fail-closed）：
//   - 必填字段缺失 ⇒ 拒绝，并点名字段与期望类型；
//   - 类型不符 ⇒ 拒绝，并点名「期望什么、收到什么」；
//   - 契约里没有的字段 ⇒ 拒绝，并列出允许的字段集合（未知字段不静默丢弃，
//     否则调用方以为生效了）；
//   - Tool 自己声明了不认识的类型 ⇒ 拒绝（schema 坏了不是放行的理由）。
//
// 允许的 Parameter.Type 见 tool.go：string / []string / float / int / bool。
// JSON 解码出来的数字是 float64，因此在进程内传入 int、从 HTTP 传入
// float64 都算合法——按**值**判型，不按 Go 的具体类型判。

// SchemaViolation 是一次入参 schema 校验失败的结构化记录。
//
// 字段即审计材料：Tool + Field 定位调用，Reason 说明失败种类，Expected/Got
// 说明「期望什么、收到什么」。Error() 的文案要能直接给人看——排障时不需要
// 再去翻 Tool 的 Parameters()。
type SchemaViolation struct {
	Tool     string `json:"tool"`
	Field    string `json:"field"`
	Reason   string `json:"reason"`
	Expected string `json:"expected"`
	Got      string `json:"got"`
}

// schemaViolation 的 Reason 取值。
const (
	// violationMissing：必填字段缺失（未传或传了 null）。
	violationMissing = "missing"
	// violationType：值类型与声明不符。
	violationType = "type"
	// violationUnknown：字段不在 Tool 的 Parameters() 里。
	violationUnknown = "unknown"
	// violationSchema：Tool 声明了本包不认识的类型（schema 本身有问题）。
	violationSchema = "schema"
)

// diagnose 把违规记录折成统一的三要素错误（E-V29-2）：
// 谁的问题 / 点名哪个字段 / 怎么修。
//
// 三种入参违规的 owner 都是「用户输入」；而「工具声明的类型本包不认识」是
// **工具声明写错了**，owner 是平台配置 —— 让调用方照着它改入参永远改不好。
func (v *SchemaViolation) diagnose() *diag.Error {
	switch v.Reason {
	case violationMissing:
		return diag.New(diag.OwnerUserInput, "tools.ValidateArgs",
			fmt.Sprintf("工具 %q 的必填入参 %q", v.Tool, v.Field),
			fmt.Sprintf("缺少必填字段（期望类型 %s）", v.Expected),
			fmt.Sprintf("补上字段 %q（类型 %s）后重新调用", v.Field, v.Expected))
	case violationType:
		return diag.New(diag.OwnerUserInput, "tools.ValidateArgs",
			fmt.Sprintf("工具 %q 的入参 %q", v.Tool, v.Field),
			fmt.Sprintf("类型不符（期望 %s，收到 %s）", v.Expected, v.Got),
			fmt.Sprintf("按声明类型 %s 传值后重新调用（当前收到 %s）", v.Expected, v.Got))
	case violationUnknown:
		return diag.New(diag.OwnerUserInput, "tools.ValidateArgs",
			fmt.Sprintf("工具 %q 的入参 %q", v.Tool, v.Field),
			fmt.Sprintf("不在契约里（允许的字段：%s）", v.Expected),
			fmt.Sprintf("删掉字段 %q 或改用允许的字段：%s", v.Field, v.Expected))
	default:
		return diag.New(diag.OwnerPlatform, "tools.ValidateArgs",
			fmt.Sprintf("工具 %q 的参数 %q 的声明", v.Tool, v.Field),
			fmt.Sprintf("声明了不支持的 schema 类型 %s", v.Expected),
			"修正该 Tool 的 Parameters() 声明：类型只能是 string/[]string/float/int/bool")
	}
}

func (v *SchemaViolation) Error() string { return v.diagnose().Error() }

// Unwrap 把三要素错误与 ErrInvalidArgs 一起交出：
// 前者给使用者看，后者给调用方做 errors.Is 分类。
func (v *SchemaViolation) Unwrap() []error { return []error{v.diagnose(), ErrInvalidArgs} }

// knownParamTypes 是本包支持的入参类型集合（与 tool.go 的注释一一对应）。
var knownParamTypes = map[string]bool{
	"string":   true,
	"[]string": true,
	"float":    true,
	"int":      true,
	"bool":     true,
}

// KnownParamType 报告 t 是否是本包支持的入参类型名。
//
// 供复用同一套类型词汇的上层（如 pkg/ai/skill 的技能声明）做**声明期**校验：
// 复制一份类型清单迟早会与本包漂移，让「声明合法但执行时被判 schema 坏」。
func KnownParamType(t string) bool {
	return knownParamTypes[t]
}

// ValidateArgs 按 Tool 声明的 Parameters 校验一次调用的入参。
//
// 遍历顺序固定（先按声明顺序查必有/类型，再按字典序查未知字段），因此同一
// 份非法入参每次得到的违规记录相同——审计与测试都能稳定断言。
//
// params 为空且 args 非空时，所有字段都会被判为未知：没有契约的工具不接受
// 任何入参，这比「随便传什么都放行」安全。
func ValidateArgs(tool string, params []Parameter, args map[string]interface{}) error {
	declared := make(map[string]Parameter, len(params))
	for _, p := range params {
		if !knownParamTypes[p.Type] {
			return &SchemaViolation{
				Tool:     tool,
				Field:    p.Name,
				Reason:   violationSchema,
				Expected: p.Type,
				Got:      "unknown schema type",
			}
		}
		declared[p.Name] = p
	}

	for _, p := range params {
		value, present := args[p.Name]
		// JSON null 与「没传」同义：都按缺失处理。
		if !present || value == nil {
			if p.Required {
				return &SchemaViolation{
					Tool:     tool,
					Field:    p.Name,
					Reason:   violationMissing,
					Expected: p.Type,
					Got:      "missing",
				}
			}
			continue
		}
		if !matchesParamType(p.Type, value) {
			return &SchemaViolation{
				Tool:     tool,
				Field:    p.Name,
				Reason:   violationType,
				Expected: p.Type,
				Got:      describeValue(value),
			}
		}
	}

	unknown := make([]string, 0, len(args))
	for name := range args {
		if _, ok := declared[name]; ok {
			continue
		}
		unknown = append(unknown, name)
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return &SchemaViolation{
			Tool:     tool,
			Field:    unknown[0],
			Reason:   violationUnknown,
			Expected: allowedFields(params),
			Got:      describeValue(args[unknown[0]]),
		}
	}
	return nil
}

// allowedFields 渲染契约里的字段集合（按声明顺序，空契约显示为「无」）。
func allowedFields(params []Parameter) string {
	if len(params) == 0 {
		return "无"
	}
	out := ""
	for i, p := range params {
		if i > 0 {
			out += ", "
		}
		out += p.Name
	}
	return out
}

// matchesParamType 按**值**判断 v 是否符合声明的类型。
//
// 数字的宽容度是刻意的：JSON 只有一种 number，解码成 float64；进程内调用方
// 常直接用 int。两者都表示同一个数值，因此 int/float 互相接受（int 额外要求
// 没有小数部分），否则「HTTP 传 20」和「进程内传 20」会得到不同结论。
func matchesParamType(declared string, v interface{}) bool {
	switch declared {
	case "string":
		_, ok := v.(string)
		return ok
	case "bool":
		_, ok := v.(bool)
		return ok
	case "float":
		_, ok := numericValue(v)
		return ok
	case "int":
		n, ok := numericValue(v)
		if !ok {
			return false
		}
		return n == float64(int64(n))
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

// describeValue 把收到的值渲染成「期望/收到」里的「收到」。
//
// 对容器类型只报种类不报内容：入参可能很长，违规记录要能安全落审计日志。
func describeValue(v interface{}) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "bool"
	case float64:
		return "number(float64)"
	case float32:
		return "number(float32)"
	case int:
		return "number(int)"
	case int32, int64:
		return fmt.Sprintf("number(%T)", v)
	case json.Number:
		return "number(json.Number)"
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
