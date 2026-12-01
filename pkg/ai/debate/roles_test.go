package debate

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRoles 钉的是「谁能说什么」与「越界即拒绝」（E-V41-1 的角色半边）。
func TestRoles(t *testing.T) {
	t.Run("分析/风控/反方可以提论点，主席不能", func(t *testing.T) {
		for _, r := range []Role{RoleAnalyst, RoleRisk, RoleAdversary} {
			require.NoError(t, r.Authorize(ActionClaim), "角色 %q 应能提论点", r)
		}
		err := RoleChair.Authorize(ActionClaim)
		require.Error(t, err, "主席不应能自己塞论点进结论")
		assert.True(t, errors.Is(err, ErrRoleOutOfBounds))
	})

	t.Run("只有风控可以否决", func(t *testing.T) {
		require.NoError(t, RoleRisk.Authorize(ActionVeto))
		for _, r := range []Role{RoleAnalyst, RoleAdversary, RoleChair} {
			assert.False(t, r.Allows(ActionVeto), "角色 %q 不应有否决权", r)
		}
	})

	t.Run("执行类动作在任何角色下都越界", func(t *testing.T) {
		for _, r := range Roles() {
			for _, a := range []Action{ActionOverrideRisk, ActionPlaceOrder, ActionChangeRiskLimit} {
				err := r.Authorize(a)
				require.Error(t, err, "角色 %q 不应能发起 %q", r, a)
				assert.True(t, errors.Is(err, ErrRoleOutOfBounds), "越界必须可分类：%v", err)
				assert.Contains(t, err.Error(), string(a), "拒绝理由必须点名动作")
				assert.Contains(t, err.Error(), string(r), "拒绝理由必须点名角色")
			}
		}
	})

	t.Run("未知角色与越界分开", func(t *testing.T) {
		err := Role("trader").Authorize(ActionClaim)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrUnknownRole))
		assert.False(t, errors.Is(err, ErrRoleOutOfBounds), "写错名字不是越界，别混为一谈")
	})

	t.Run("越界论点被拒且不进结论", func(t *testing.T) {
		rec := &Record{Topic: "把某策略的止损放开到 20%", Arguments: []Argument{
			{
				Role:   RoleAnalyst,
				Claim:  "回测显示放开止损能提高 Sharpe",
				Stance: StanceSupport,
				// 证据合法，但动作是绕开风控 —— 安全判定优先于证据质量。
				Evidence: []Evidence{{Source: SourceBacktest, RefID: "bt-42"}},
				Actions:  []Action{ActionOverrideRisk},
			},
		}}

		kind, err := rec.Admit(rec.Arguments[0])
		require.Error(t, err)
		assert.Equal(t, DropRoleOutOfBounds, kind)
		assert.True(t, errors.Is(err, ErrRoleOutOfBounds))

		c := rec.Conclude()
		assert.Empty(t, c.Admitted, "越界论点不得进入结论")
		assert.Equal(t, VerdictInconclusive, c.Verdict)
		require.Len(t, c.RoleViolations(), 1)
		assert.Contains(t, c.RoleViolations()[0].Reason, "override_risk")
		assert.Empty(t, c.Evidence, "被拒的论点不能把证据带进结论")
	})
}
