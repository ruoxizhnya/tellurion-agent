// Package diag 统一 agent 侧面向使用者的错误口径（E-V29-2）。
//
// 一条合格的错误必须答出三件事，缺一条就不合格：
//  1. **谁的问题** —— owner：用户输入 / 策略定义 / 平台配置 / 上游服务；
//  2. **具体缺什么或错在哪** —— subject 点名字段、文件或产物坐标；
//  3. **怎么修** —— remedy 给出下一步动作。
//
// 为什么不是「写长一点的中文」：自由文本没法被断言，也没法被机器区分
// 「参数错误」和「入参 lookback_min 超出窗口能支撑的上界 63」。三要素是
// **结构**，测试可以对每一条拒绝断言 `diag.Validate(err) == nil`，而不必
// 逐个背文案。
//
// 「参数错误」「执行失败」这类笼统文案在构造期就被拒绝：`New` 会 panic。
// 三要素的内容都是代码里的静态字面量，写错是编程错误（与 regexp.MustCompile
// 同性质）—— CI 里任何走到该出口的用例都会先打红，不会让一句「参数错误」
// 悄悄发到使用者面前。
package diag

import (
	"errors"
	"fmt"
	"strings"
)

// Owner 是「这是谁的问题」。只有四类：其余归属都是这三类之一的措辞变体，
// 允许自定义会让「owner」退化成又一个自由文本字段。
type Owner string

const (
	// OwnerUserInput 表示调用方给的输入不成立（描述、入参、票池、区间）。
	OwnerUserInput Owner = "用户输入"
	// OwnerStrategy 表示策略 / 技能声明（或它声明的产物）不成立。
	OwnerStrategy Owner = "策略定义"
	// OwnerPlatform 表示平台自身的装配与配置（未装配、部署口径漂移、工具声明坏了）。
	OwnerPlatform Owner = "平台配置"
	// OwnerUpstream 表示上游服务（core / data / 模型）返回了失败或不可用。
	OwnerUpstream Owner = "上游服务"
)

// Valid 报告 owner 是否是四类之一。
func (o Owner) Valid() bool {
	switch o {
	case OwnerUserInput, OwnerStrategy, OwnerPlatform, OwnerUpstream:
		return true
	default:
		return false
	}
}

// vagueTexts 是明确不合格的笼统文案（小写后精确匹配）。
//
// 只做**整句精确匹配**而不做包含匹配：合格文案里出现「失败」很正常
// （「core 500 执行失败，窗口 [a,b] 未产出净值」），把包含也算进去会逼人
// 为避免误伤而绕词，最后又回到含糊其辞。
var vagueTexts = map[string]struct{}{
	"错误":                {},
	"失败":                {},
	"出错":                {},
	"参数错误":              {},
	"参数有误":              {},
	"执行失败":              {},
	"未知错误":              {},
	"内部错误":              {},
	"error":             {},
	"failed":            {},
	"failure":           {},
	"invalid parameter": {},
	"invalid argument":  {},
	"bad request":       {},
	"unknown error":     {},
}

// Error 是三要素错误。
//
// 字段不导出：唯一构造入口是 New / WithCause，二者都会做构造期校验，
// 因此不存在「先建出来再忘记校验」的路径。
type Error struct {
	owner   Owner
	op      string
	subject string
	problem string
	remedy  string
	cause   error
}

// New 构造一条合格的使用者错误。任一要素缺失或笼统即 panic（见包注释）。
//
// op 是出口名（如 "intent.parse" / "tools.ValidateArgs"），用于定位是哪一处
// 拒绝；它进文案但不参与三要素判定之外的分级。
func New(owner Owner, op, subject, problem, remedy string) *Error {
	return WithCause(owner, op, subject, problem, remedy, nil)
}

// WithCause 同 New，并把分类哨兵挂到 Unwrap 上。
//
// 保留哨兵是为了不把既有的 errors.Is 分类线换掉：三要素讲「怎么修」，
// 哨兵讲「属于哪一类」，两者服务不同调用方。
func WithCause(owner Owner, op, subject, problem, remedy string, cause error) *Error {
	e := &Error{
		owner:   owner,
		op:      strings.TrimSpace(op),
		subject: strings.TrimSpace(subject),
		problem: strings.TrimSpace(problem),
		remedy:  strings.TrimSpace(remedy),
		cause:   cause,
	}
	if err := e.Validate(); err != nil {
		panic(fmt.Sprintf("diag: 构造了不合格的使用者错误（%v）：%s", err, e.describe()))
	}
	return e
}

// Owner 返回归属。
func (e *Error) Owner() Owner { return e.owner }

// Op 返回产生这条错误的出口名。
func (e *Error) Op() string { return e.op }

// Subject 返回被点名的字段 / 文件 / 产物坐标。
func (e *Error) Subject() string { return e.subject }

// Problem 返回「具体缺什么或错在哪」。
func (e *Error) Problem() string { return e.problem }

// Remedy 返回「怎么修」。
func (e *Error) Remedy() string { return e.remedy }

// Cause 返回分类哨兵（可为 nil）。
func (e *Error) Cause() error { return e.cause }

// Unwrap 让 errors.Is/As 穿过三要素错误看到分类哨兵。
func (e *Error) Unwrap() error { return e.cause }

// Error 渲染成一段可直接展示给使用者的文案：谁的问题 → 错在哪 → 怎么修。
func (e *Error) Error() string { return e.describe() }

func (e *Error) describe() string {
	return fmt.Sprintf("%s错误（%s）：%s —— %s；怎么修：%s",
		e.owner, e.op, e.subject, e.problem, e.remedy)
}

// Validate 检查三要素是否齐全且不笼统。
//
// 它是 TestErrorOwnership 的判据：每个面向使用者的出口产出的错误都必须
// 过这一关。返回值 nil 才合格。
func (e *Error) Validate() error {
	if !e.owner.Valid() {
		return fmt.Errorf("owner 必须是 用户输入/策略定义/平台配置/上游服务 之一，实际 %q", e.owner)
	}
	if e.op == "" {
		return errors.New("缺少 op：说不清哪个出口拒绝的")
	}
	if e.subject == "" {
		return errors.New("缺少 subject：没有点名字段 / 文件 / 产物坐标")
	}
	if isVague(e.problem) {
		return fmt.Errorf("problem 必须点明具体缺什么或错在哪，实际 %q", e.problem)
	}
	if isVague(e.remedy) {
		return fmt.Errorf("remedy 必须给出下一步动作，实际 %q", e.remedy)
	}
	return nil
}

// Validate 检查 err 链上是否有一条约定的三要素错误。
//
// 用法是一条断言：`diag.Validate(err)` 为 nil 才算合格。没有三要素结构的
// 错误（裸 fmt.Errorf、直接返回的上游错误）也判不合格 —— 「把底层错误原样
// 抛给使用者」正是这条要求要消灭的形态。
func Validate(err error) error {
	if err == nil {
		return errors.New("diag: 没有错误可校验（用例期望 ok=false）")
	}
	var de *Error
	if !errors.As(err, &de) {
		return fmt.Errorf("diag: 错误没有三要素结构（%T）：%v", err, err)
	}
	return de.Validate()
}

// isVague 报告 text 是否为空或属于笼统文案集合。
func isVague(text string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(text))
	if trimmed == "" {
		return true
	}
	_, bad := vagueTexts[trimmed]
	return bad
}
