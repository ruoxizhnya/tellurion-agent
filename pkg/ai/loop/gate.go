package loop

import (
	"errors"
	"fmt"
	"strings"

	"tellurion-agent/pkg/ai/debate"
)

// ErrDebateGateClosed 是「辩论未过证据门槛」的分类哨兵。
var ErrDebateGateClosed = errors.New("loop: 辩论未过证据门槛")

// Admission 是一次准入判定的结构化结果。
//
// 与「Warnings」不同，它不挂在结果旁边当提示：Passed=false 时整轮不会开跑。
// Skipped=true 表示这次没有辩论结论可判 —— 那是「没门槛」，必须与「过了门槛」
// 分开记，否则统计上会把没校验的轮次算成通过了。
type Admission struct {
	Passed  bool   `json:"passed"`
	Skipped bool   `json:"skipped,omitempty"`
	Topic   string `json:"topic,omitempty"`
	// Verdict 是委员会结论本身。
	Verdict debate.Verdict `json:"verdict,omitempty"`
	// Evidence 是结论引用的证据条数（不是「论点数」，一条证据可被多条论点引用）。
	Evidence int      `json:"evidence"`
	Reasons  []string `json:"reasons,omitempty"`
}

// GateRejection 是门槛拒绝，带逐条理由（E-V41-2 要求「拒绝并给理由」）。
type GateRejection struct {
	Topic   string
	Reasons []string
}

func (e *GateRejection) Error() string {
	return fmt.Sprintf("loop: 辩论未过证据门槛，拒绝开跑（议题 %q）：%s",
		e.Topic, strings.Join(e.Reasons, "；"))
}

// Unwrap 让调用方用 errors.Is(err, ErrDebateGateClosed) 分类。
func (e *GateRejection) Unwrap() error { return ErrDebateGateClosed }

// DebateGate 是 I-V41.P3 的准入门槛：把辩论结论折成「能不能开跑」。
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

// Admit 判定一条辩论结论能否放行。nil 结论 = 门槛未启用（Skipped）。
func (DebateGate) Admit(c *debate.Conclusion) Admission {
	if c == nil {
		return Admission{
			Passed:  true,
			Skipped: true,
			Reasons: []string{"未提供辩论结论：本轮没有委员会证据门槛可过（不是「已过门槛」）"},
		}
	}

	adm := Admission{Topic: c.Topic, Verdict: c.Verdict, Evidence: len(c.Evidence)}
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
	adm.Passed = len(reasons) == 0
	return adm
}
