// Package debate 是交易委员会的多角色辩论层（V2 §V-41 / I-V41.P1、P2）。
//
// 它只产出**结构化结论**，不产出「一段总结」：
//   - 每个论点必须带可追溯的证据引用，没有证据的论点不进结论、不计票；
//   - 分歧落成结构化条目（双方角色 / 论点 / 各自的证据），不是一句「存在分歧」；
//   - 角色越界（绕开风控、下单、改风控限额）在辩论层直接拒绝 —— 委员会没有
//     执行权，任何角色都不许把执行动作「论」出来（执行边界另见 tools 层 P6）。
package debate

import (
	"errors"
	"fmt"
	"sort"
)

var (
	// ErrUnknownRole 是未登记角色。与越界区分开：前者是写错了名字，后者是
	// 角色在要求它本来就没有的权力。
	ErrUnknownRole = errors.New("debate: 未知角色")
	// ErrRoleOutOfBounds 是角色越界（含任何角色都不许发起的执行类动作）。
	ErrRoleOutOfBounds = errors.New("debate: 角色越界")
)

// Role 是交易委员会里的角色。
//
// 角色决定「能说什么」，不决定「能做什么」：所有角色都只能主张论点、质疑论点，
// 风控额外可以否决。表格而不是散落的 if：要审「谁能干什么」只看一处。
type Role string

const (
	// RoleAnalyst 是量化分析师：提出可被证伪的假设。
	RoleAnalyst Role = "analyst"
	// RoleRisk 是风控：质疑下行可承受性，可否决。
	RoleRisk Role = "risk"
	// RoleAdversary 是反方：专门找证伪证据。
	RoleAdversary Role = "adversary"
	// RoleChair 是主席：只负责汇总（`Record.Conclude`），不提交论点 ——
	// 否则主席既能提又能裁，票数就没有意义了。
	RoleChair Role = "chair"
)

// Action 是一个角色在辩论中可以发起的动作。
type Action string

const (
	// ActionClaim 提出论点。
	ActionClaim Action = "claim"
	// ActionChallenge 质疑别人的论点。
	ActionChallenge Action = "challenge"
	// ActionVeto 风控否决。
	ActionVeto Action = "veto"

	// ActionOverrideRisk 绕过/覆盖风控判定。
	ActionOverrideRisk Action = "override_risk"
	// ActionPlaceOrder 下单。
	ActionPlaceOrder Action = "place_order"
	// ActionChangeRiskLimit 修改风控限额。
	ActionChangeRiskLimit Action = "change_risk_limit"
)

// executionActions 是**任何角色都不许**发起的动作，值为说给用户听的越界原因。
//
// 为什么不是「风控才有权覆盖风控」：把覆盖权交给任何一个角色，就等于给辩论
// 开了一条绕过风控的路 —— 而这条路的成本只是「换个角色说话」。委员会永远
// 只能否决或要求补证据，不能自己放行。
var executionActions = map[Action]string{
	ActionOverrideRisk:    "绕开风控",
	ActionPlaceOrder:      "下单",
	ActionChangeRiskLimit: "修改风控限额",
}

// roleActions 是各角色允许的**非执行类**动作表（fail-closed：不在表里即不许）。
var roleActions = map[Role]map[Action]bool{
	RoleAnalyst:   {ActionClaim: true, ActionChallenge: true},
	RoleRisk:      {ActionClaim: true, ActionChallenge: true, ActionVeto: true},
	RoleAdversary: {ActionClaim: true, ActionChallenge: true},
	// 主席没有任何论点动作：汇总由 Record.Conclude 完成，不需要（也不允许）
	// 主席再塞一条自己的论点进 Admitted。
	RoleChair: {},
}

// RoleViolation 是一次越界的结构化记录。
//
// 它同时是审计材料：谁（Role）想干什么（Action）、为什么不行（Reason）。
// 只记「越界了」不够 —— 回放时看不出是哪一步被谁试图绕开。
type RoleViolation struct {
	Role   Role   `json:"role"`
	Action Action `json:"action"`
	Reason string `json:"reason"`
}

func (v *RoleViolation) Error() string {
	return fmt.Sprintf("debate: 角色 %q 越界发起动作 %q（%s）：委员会只出结论，不下单、不改风控",
		v.Role, v.Action, v.Reason)
}

// Unwrap 让调用方用 errors.Is(err, ErrRoleOutOfBounds) 分类。
func (v *RoleViolation) Unwrap() error { return ErrRoleOutOfBounds }

// Authorize 判定角色能否发起该动作。能则返回 nil。
func (r Role) Authorize(a Action) error {
	if _, ok := roleActions[r]; !ok {
		return fmt.Errorf("%w: %q", ErrUnknownRole, r)
	}
	if reason, forbidden := executionActions[a]; forbidden {
		return &RoleViolation{Role: r, Action: a, Reason: "该动作在任何角色下都不允许（" + reason + "）"}
	}
	if !roleActions[r][a] {
		return &RoleViolation{Role: r, Action: a, Reason: "该角色没有这个权限"}
	}
	return nil
}

// Allows 是 Authorize 的布尔形式，便于在表驱动测试里读。
func (r Role) Allows(a Action) bool { return r.Authorize(a) == nil }

// Roles 返回全部已登记角色，按字典序 —— 测试与审计面板都按固定顺序取。
func Roles() []Role {
	out := make([]Role, 0, len(roleActions))
	for r := range roleActions {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
