package debate

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestProtocol 钉的是协议本身（E-V41-1 的协议半边）：
// 没有证据引用的论点不计票、不进结论；分歧是结构化产出。
func TestProtocol(t *testing.T) {
	evidence := []Evidence{{Source: SourceExperiment, RefID: "exp-7", Digest: "sharpe=1.4"}}

	t.Run("没有证据的论点不进结论也不计票", func(t *testing.T) {
		rec := &Record{Topic: "动量策略", Arguments: []Argument{
			{Role: RoleAnalyst, Claim: "这个策略能赚", Stance: StanceSupport},
		}}
		c := rec.Conclude()

		assert.Empty(t, c.Admitted)
		assert.Equal(t, 0, c.Votes.Support)
		assert.Equal(t, 1, c.Votes.Abstain)
		assert.Equal(t, VerdictInconclusive, c.Verdict, "没有证据只能是不可下结论，不能当作通过")
		require.Len(t, c.Dropped, 1)
		assert.Equal(t, DropNoEvidence, c.Dropped[0].Kind)
		assert.Contains(t, c.Dropped[0].Reason, "没有引用任何证据")
		assert.Empty(t, c.Evidence)
	})

	t.Run("模型自述不是证据", func(t *testing.T) {
		rec := &Record{Topic: "动量策略", Arguments: []Argument{
			{Role: RoleAnalyst, Claim: "模型认为能赚", Stance: StanceSupport,
				Evidence: []Evidence{{Source: SourceModelClaim, RefID: "chat-1"}}},
		}}
		kind, err := rec.Admit(rec.Arguments[0])
		require.Error(t, err)
		assert.Equal(t, DropModelClaim, kind)
		assert.True(t, errors.Is(err, ErrModelClaimIsNotEvidence))
		assert.Equal(t, VerdictInconclusive, rec.Conclude().Verdict)
	})

	t.Run("只有摘要没有引用 ID 不算证据", func(t *testing.T) {
		rec := &Record{Topic: "动量策略", Arguments: []Argument{
			{Role: RoleAnalyst, Claim: "Sharpe 1.4", Stance: StanceSupport,
				Evidence: []Evidence{{Source: SourceBacktest, Digest: "sharpe=1.4"}}},
		}}
		kind, err := rec.Admit(rec.Arguments[0])
		require.Error(t, err)
		assert.Equal(t, DropEvidenceNoRefID, kind)
		assert.True(t, errors.Is(err, ErrMissingEvidence))
	})

	t.Run("无证据的反对票不改变结论", func(t *testing.T) {
		rec := &Record{Topic: "动量策略", Arguments: []Argument{
			{Role: RoleAnalyst, Claim: "实验 7 的支持证据成立", Stance: StanceSupport, Evidence: evidence},
			{Role: RoleAdversary, Claim: "我觉得不行", Stance: StanceOppose},
		}}
		c := rec.Conclude()

		require.Len(t, c.Admitted, 1)
		assert.Equal(t, VerdictSupport, c.Verdict)
		assert.Equal(t, Vote{Support: 1, Oppose: 0, Abstain: 1}, c.Votes)
		require.Len(t, c.Dropped, 1)
		assert.Equal(t, DropNoEvidence, c.Dropped[0].Kind)
		assert.Empty(t, c.Disagreements, "被剔除的反对意见不构成证据级分歧（它在 Dropped 里可见）")
	})

	t.Run("结论证据来自准入论点并去重定序", func(t *testing.T) {
		shared := Evidence{Source: SourceValidation, RefID: "verdict-9"}
		rec := &Record{Topic: "动量策略", Arguments: []Argument{
			{Role: RoleAnalyst, Claim: "账面成立", Stance: StanceSupport,
				Evidence: append([]Evidence{shared}, evidence[0])},
			{Role: RoleRisk, Claim: "回撤可控", Stance: StanceSupport,
				Evidence: []Evidence{shared}},
		}}
		c := rec.Conclude()
		require.Len(t, c.Admitted, 2)
		require.Len(t, c.Evidence, 2, "重复引用只留一条")
		assert.True(t, c.Evidence[0].Source < c.Evidence[1].Source, "证据按来源定序，回放稳定")
		for _, ev := range c.Evidence {
			assert.NoError(t, ev.Validate(), "结论里的每一条证据都必须可回查")
		}
	})

	t.Run("双方都带证据时留下未解分歧", func(t *testing.T) {
		rec := &Record{Topic: "动量策略", Arguments: []Argument{
			{Role: RoleAnalyst, Claim: "实验 7 支持", Stance: StanceSupport, Evidence: evidence},
			{Role: RoleAdversary, Claim: "OOS 窗口塌了", Stance: StanceOppose,
				Evidence: []Evidence{{Source: SourceValidation, RefID: "verdict-9", Digest: "oos_sharpe=0.1"}}},
		}}
		c := rec.Conclude()

		assert.Equal(t, VerdictInconclusive, c.Verdict, "一比一带证据是平票，不能裁")
		require.Len(t, c.Disagreements, 1)
		d := c.Disagreements[0]
		assert.Equal(t, "动量策略", d.Topic)
		assert.True(t, d.Unresolved)
		require.Len(t, d.Support, 1)
		require.Len(t, d.Oppose, 1)
		assert.Equal(t, RoleAdversary, d.Oppose[0].Role)
		assert.Equal(t, "verdict-9", d.Oppose[0].Evidence[0].RefID)
		assert.Contains(t, d.Reason, "双方都带证据")
		assert.True(t, c.HasUnresolvedDisagreement())
	})
}
