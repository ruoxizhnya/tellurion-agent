package loop

import (
	"errors"
	"fmt"
	"strings"

	"tellurion-agent/pkg/ai/debate"
	"tellurion-agent/pkg/ai/diag"
)

// ErrDebateGateClosed 是「辩论未过证据门槛」的分类哨兵。
var ErrDebateGateClosed = errors.New("loop: 辩论未过证据门槛")

// AdmissionState 是准入判定的三态。
//
// 为什么是必填枚举而不是两个 bool：`passed` 与 `skipped` 两个布尔字段太容易在
// 调用方被写成 `if !adm.Passed` 或 `if adm.Passed || adm.Skipped`，于是「没开会」
// 悄悄等于「通过」。三态是**不同的值**，零值（""）不属于任何一态，`Passed()`
// 只认显式的 `AdmissionPassed` —— 构造出来的零值、未开会、被拒绝，都不可能
// 冒充通过。
type AdmissionState string

const (
	// AdmissionPassed 表示委员会真的开了会，结论过了证据门槛。
	AdmissionPassed AdmissionState = "passed"
	// AdmissionRejected 表示委员会开了会，但结论没过门槛（含「证据不齐 ⇒ 无法评估」）。
	AdmissionRejected AdmissionState = "rejected"
	// AdmissionNotConvened 表示没有可判的结论（未装配 / 委员会没产出）。
	//
	// 它不是「通过」：上层必须按拒绝或显式降级处理。
	AdmissionNotConvened AdmissionState = "not_convened"
)

// Admission 是一次准入判定的结构化结果。
//
// 与「Warnings」不同，它不挂在结果旁边当提示：只要不是 AdmissionPassed，这一轮
// 的结果就不算交付。
type Admission struct {
	// State 是必填的三态。零值是非法态（Valid()==false），不可能被当成通过。
	State AdmissionState `json:"state"`
	Topic string         `json:"topic,omitempty"`
	// Verdict 是委员会结论本身（未开会时为空）。
	Verdict debate.Verdict `json:"verdict,omitempty"`
	// Evidence 是结论引用的证据条数（不是「论点数」，一条证据可被多条论点引用）。
	Evidence int      `json:"evidence"`
	Reasons  []string `json:"reasons,omitempty"`
}

// Passed 是唯一的通过判定入口：只有显式 AdmissionPassed 才为真。
func (a Admission) Passed() bool { return a.State == AdmissionPassed }

// Skipped 报告「未开会」。它与 Passed() 互斥且不可互推。
func (a Admission) Skipped() bool { return a.State == AdmissionNotConvened }

// Valid 报告三态是否合法。零值（空字符串）不是任何一态。
func (a Admission) Valid() bool {
	switch a.State {
	case AdmissionPassed, AdmissionRejected, AdmissionNotConvened:
		return true
	default:
		return false
	}
}

// GateRejection 是门槛拒绝，带逐条理由（E-V41-2 要求「拒绝并给理由」）。
type GateRejection struct {
	Topic   string
	Reasons []string
}

func (e *GateRejection) Error() string { return e.diagnose().Error() }

// diagnose 把门槛拒绝折成三要素错误（E-V29-2）。
//
// owner 是策略定义：被拒的是这一轮产出的交付物，不是调用方输入。修法按
// 拒绝理由的类型给出 —— 缺证据就补证据，角色越界就查提案来源，未解分歧
// 交给人裁；一句「重试」在这里是错的（同一份产物重跑，结论不会变）。
func (e *GateRejection) diagnose() *diag.Error {
	return diag.New(diag.OwnerStrategy, "loop.DebateGate",
		fmt.Sprintf("议题 %q 的交付产物", e.Topic),
		"辩论未过证据门槛，结果不予交付："+strings.Join(e.Reasons, "；"),
		"按拒绝理由补齐证据（回测结果引用 / 验证裁决 / 因子证据）、复核角色越界与未解分歧后重跑委员会；修复前这一轮结果不得交付")
}

// Unwrap 同时交出三要素与分类哨兵：调用方用 errors.Is(err, ErrDebateGateClosed)
// 分流，使用者读三要素文案。
func (e *GateRejection) Unwrap() []error { return []error{e.diagnose(), ErrDebateGateClosed} }

// DebateGate 是 I-V41.P3 的准入门槛：把辩论结论折成「这份结果能不能交付」。
//
// 四条不放行（任一条命中即拒绝，理由全部收齐后一起报）：
//  1. 有角色越界的论点 —— 安全事件，一次就够否掉整条结论；
//  2. 结论不可下 —— 没有带证据的论点，或平票；
//  3. 有未解分歧 —— 双方都带证据，机器没有资格替人挑一边；
//  4. 结论为反对。
//
// 即使四条都过，结论也必须真的引用了证据：`Verdict=support` 却没有证据是
// 自相矛盾的输入，按未过处理。
type DebateGate struct{}

// Admit 判定一条辩论结论能否放行。nil 结论 = 未开会（不是「没门槛所以通过」）。
func (DebateGate) Admit(c *debate.Conclusion) Admission {
	if c == nil {
		return Admission{
			State: AdmissionNotConvened,
			Reasons: []string{"交易委员会没有产出结论（未装配或未开会）：这不是「没门槛所以放行」，" +
				"上层必须按未开会处理（拒绝或显式降级）"},
		}
	}

	adm := Admission{State: AdmissionPassed, Topic: c.Topic, Verdict: c.Verdict, Evidence: len(c.Evidence)}
	var reasons []string
	// 复检 `Admitted`：结论可能是从 JSON 解出来的，不是每条都经过 Conclude。
	// 只信字段等于让「没有证据的论点」绕过辩论层唯一的证据闸门。
	for i, a := range c.Admitted {
		if err := a.Validate(); err != nil {
			reasons = append(reasons, fmt.Sprintf("结论含不合格论点（#%d 角色 %q）：%v", i, a.Role, err))
		}
	}
	for _, d := range c.RoleViolations() {
		reasons = append(reasons, "角色越界：角色 "+string(d.Role)+" 的论点被拒（"+d.Reason+"）")
	}
	switch c.Verdict {
	case debate.VerdictInconclusive:
		reasons = append(reasons, "结论不可下："+c.Reason)
	case debate.VerdictOppose:
		reasons = append(reasons, fmt.Sprintf("委员会结论为反对（%d 票反对 / %d 票支持）",
			c.Votes.Oppose, c.Votes.Support))
	}
	for _, d := range c.Disagreements {
		if d.Unresolved {
			reasons = append(reasons, "存在未解分歧："+d.Reason)
		}
	}
	if len(c.Evidence) == 0 {
		reasons = append(reasons, "结论没有引用任何证据")
	}

	adm.Reasons = reasons
	if len(reasons) > 0 {
		adm.State = AdmissionRejected
	}
	return adm
}
