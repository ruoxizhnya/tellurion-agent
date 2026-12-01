package loop

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai/debate"
)

// conclusionWith 由一组论点折出结论，省掉每个用例重复写 Record。
func conclusionWith(args ...debate.Argument) debate.Conclusion {
	rec := &debate.Record{Topic: "动量策略 lookback=20", Arguments: args}
	return rec.Conclude()
}

func evidencedSupport() debate.Argument {
	return debate.Argument{
		Role: debate.RoleAnalyst, Claim: "实验 7 的 OOS 未塌", Stance: debate.StanceSupport,
		Evidence: []debate.Evidence{{Source: debate.SourceExperiment, RefID: "exp-7", Digest: "sharpe=1.4"}},
	}
}

// TestDebateGate 钉 E-V41-2（I-V41.P3）：未过证据门槛拒绝开跑并给理由，
// 而不是跑起来再挂个 warning。
func TestDebateGate(t *testing.T) {
	ctx := context.Background()

	t.Run("带证据的结论准行并记下准入结果", func(t *testing.T) {
		c := conclusionWith(evidencedSupport())
		runner := &fakeTryRunner{}
		out, err := NewController(runner, &scriptedProposer{}, nil).Run(ctx,
			Config{RunID: "run-admit", Description: "动量策略", MaxTries: 2, Debate: &c})
		require.NoError(t, err)
		require.Len(t, out.Tries, 2)
		require.NotNil(t, out.Admission)
		assert.True(t, out.Admission.Passed)
		assert.False(t, out.Admission.Skipped)
		assert.Equal(t, 1, out.Admission.Evidence)
		assert.Equal(t, debate.VerdictSupport, out.Admission.Verdict)
	})

	t.Run("没有证据的结论拒绝开跑", func(t *testing.T) {
		c := conclusionWith(debate.Argument{
			Role: debate.RoleAnalyst, Claim: "这个策略能赚", Stance: debate.StanceSupport,
		})
		runner := &fakeTryRunner{}
		_, err := NewController(runner, &scriptedProposer{}, nil).Run(ctx,
			Config{RunID: "run-noev", Description: "动量策略", MaxTries: 3, Debate: &c})

		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrDebateGateClosed))
		var rejection *GateRejection
		require.ErrorAs(t, err, &rejection)
		joined := rejection.Error()
		assert.Contains(t, joined, "拒绝开跑")
		assert.Contains(t, joined, "结论不可下", "拒绝理由必须点名缺什么")
		assert.Contains(t, joined, "没有引用任何证据")
		assert.Empty(t, runner.calls, "门槛没过就一次都不该试")
	})

	t.Run("角色越界一次就否掉整条结论", func(t *testing.T) {
		c := conclusionWith(debate.Argument{
			Role: debate.RoleAnalyst, Claim: "放开止损能提高 Sharpe", Stance: debate.StanceSupport,
			Evidence: []debate.Evidence{{Source: debate.SourceBacktest, RefID: "bt-42"}},
			Actions:  []debate.Action{debate.ActionOverrideRisk},
		})
		runner := &fakeTryRunner{}
		_, err := NewController(runner, &scriptedProposer{}, nil).Run(ctx,
			Config{RunID: "run-violation", Description: "动量策略", MaxTries: 1, Debate: &c})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "角色越界")
		assert.Contains(t, err.Error(), "override_risk")
		assert.Empty(t, runner.calls)
	})

	t.Run("双方都带证据的未解分歧不能放行", func(t *testing.T) {
		c := conclusionWith(
			evidencedSupport(),
			debate.Argument{
				Role: debate.RoleAdversary, Claim: "OOS 窗口塌了", Stance: debate.StanceOppose,
				Evidence: []debate.Evidence{{Source: debate.SourceValidation, RefID: "verdict-9"}},
			},
		)
		runner := &fakeTryRunner{}
		_, err := NewController(runner, &scriptedProposer{}, nil).Run(ctx,
			Config{RunID: "run-dispute", Description: "动量策略", MaxTries: 1, Debate: &c})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "未解分歧")
		assert.Empty(t, runner.calls)
	})

	t.Run("有证据的反对结论拒绝开跑", func(t *testing.T) {
		c := conclusionWith(debate.Argument{
			Role: debate.RoleRisk, Claim: "回撤超出可承受范围", Stance: debate.StanceOppose,
			Evidence: []debate.Evidence{{Source: debate.SourceValidation, RefID: "verdict-11"}},
		})
		runner := &fakeTryRunner{}
		_, err := NewController(runner, &scriptedProposer{}, nil).Run(ctx,
			Config{RunID: "run-oppose", Description: "动量策略", MaxTries: 1, Debate: &c})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "结论为反对")
		assert.Empty(t, runner.calls)
	})

	t.Run("手搓的结论不能夹带无证据论点", func(t *testing.T) {
		// 模拟「结论由 JSON 解出、没经过 Record.Conclude」：顶层字段都齐，
		// 但 Admitted 里混进一条没有证据的论点。
		c := debate.Conclusion{
			Topic:   "动量策略",
			Verdict: debate.VerdictSupport,
			Votes:   debate.Vote{Support: 1},
			Admitted: []debate.Argument{
				{Role: debate.RoleAnalyst, Claim: "模型说能赚", Stance: debate.StanceSupport},
			},
			Evidence: []debate.Evidence{{Source: debate.SourceBacktest, RefID: "bt-1"}},
		}
		runner := &fakeTryRunner{}
		_, err := NewController(runner, &scriptedProposer{}, nil).Run(ctx,
			Config{RunID: "run-forged", Description: "动量策略", MaxTries: 1, Debate: &c})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "结论含不合格论点")
		assert.Contains(t, err.Error(), "没有引用任何证据")
		assert.Empty(t, runner.calls)
	})

	t.Run("没有辩论结论时如实记 Skipped 而不是通过", func(t *testing.T) {
		runner := &fakeTryRunner{}
		out, err := NewController(runner, &scriptedProposer{}, nil).Run(ctx,
			Config{RunID: "run-skip", Description: "动量策略", MaxTries: 2})
		require.NoError(t, err)
		require.Len(t, out.Tries, 2, "没有门槛时照常探索")
		require.NotNil(t, out.Admission)
		assert.True(t, out.Admission.Skipped, "「没门槛」必须与「过门槛」分开记")
		assert.Contains(t, out.Admission.Reasons[0], "没有委员会证据门槛可过")
	})
}
