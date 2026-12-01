package loop

import (
	"context"
	"errors"
	"testing"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai/debate"
	"tellurion-agent/pkg/ai/pipeline"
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

// stubCommittee 顶替真委员会：这些用例只测门槛对**结论**怎么判，
// 结论由用例直接给定。真委员会（读真实案卷）的行为由 debate.TestCommittee
// 与「产物被删掉后判不了」一条钉住。
type stubCommittee struct {
	conclusion *debate.Conclusion
	dockets    []debate.Docket
}

func (s *stubCommittee) Convene(d debate.Docket) *debate.Conclusion {
	s.dockets = append(s.dockets, d)
	return s.conclusion
}

// committeeWith 构造一个固定结论的替身委员会。
func committeeWith(c *debate.Conclusion) *stubCommittee { return &stubCommittee{conclusion: c} }

// noPersistedCoordinateRunner 模拟「跑完了但产物没落库」：没有回测作业 ID、
// 没有实验行。委员会据此判不出东西 —— 这正是「删掉产物再开会」的形态。
type noPersistedCoordinateRunner struct{}

func (noPersistedCoordinateRunner) Execute(context.Context, string, pipeline.BacktestRunner) (*pipeline.Result, error) {
	return &pipeline.Result{
		Status:         pipeline.StageComplete,
		BacktestResult: &domain.BacktestResult{SharpeRatio: 1.1},
	}, nil
}

// TestDebateGate 钉 E-V41-2（I-V41.P3）：委员会结论未过证据门槛时结果不予交付，
// 且三态在返回值上互不可推。
//
// 门槛在**跑完之后**判：委员会读的是本轮产物；拒绝的是交付，不是事实
// （Tries 照旧留在结果里）。
func TestDebateGate(t *testing.T) {
	ctx := context.Background()

	newCtrl := func(c Committee) *Controller {
		return NewController(&fakeTryRunner{}, &scriptedProposer{}, nil).WithCommittee(c)
	}

	t.Run("证据齐全的结论准行并记下准入结果", func(t *testing.T) {
		c := conclusionWith(evidencedSupport())
		stub := committeeWith(&c)
		runner := &fakeTryRunner{}
		out, err := NewController(runner, &scriptedProposer{}, nil).WithCommittee(stub).Run(ctx,
			Config{RunID: "run-admit", Description: "动量策略", MaxTries: 2})
		require.NoError(t, err)
		require.Len(t, out.Tries, 2)
		require.NotNil(t, out.Admission)
		assert.True(t, out.Admission.Passed())
		assert.False(t, out.Admission.Skipped())
		assert.True(t, out.Admission.Valid())
		assert.Equal(t, AdmissionPassed, out.Admission.State)
		assert.Equal(t, 1, out.Admission.Evidence)
		assert.Equal(t, debate.VerdictSupport, out.Admission.Verdict)
		require.Len(t, stub.dockets, 1, "委员会只开一次会")
		assert.Equal(t, "动量策略", stub.dockets[0].Topic)
	})

	t.Run("没有证据的结论拒绝交付", func(t *testing.T) {
		c := conclusionWith(debate.Argument{
			Role: debate.RoleAnalyst, Claim: "这个策略能赚", Stance: debate.StanceSupport,
		})
		runner := &fakeTryRunner{}
		out, err := NewController(runner, &scriptedProposer{}, nil).WithCommittee(committeeWith(&c)).Run(ctx,
			Config{RunID: "run-noev", Description: "动量策略", MaxTries: 3})

		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrDebateGateClosed))
		var rejection *GateRejection
		require.ErrorAs(t, err, &rejection)
		joined := rejection.Error()
		assert.Contains(t, joined, "不予交付")
		assert.Contains(t, joined, "结论不可下", "拒绝理由必须点名缺什么")
		assert.Contains(t, joined, "没有引用任何证据")
		require.Len(t, runner.calls, 3, "门槛在跑完后判：尝试照常执行，拒绝的是交付")
		require.NotNil(t, out.Admission)
		assert.Equal(t, AdmissionRejected, out.Admission.State)
		assert.False(t, out.Admission.Passed())
	})

	t.Run("角色越界一次就否掉整条结论", func(t *testing.T) {
		c := conclusionWith(debate.Argument{
			Role: debate.RoleAnalyst, Claim: "放开止损能提高 Sharpe", Stance: debate.StanceSupport,
			Evidence: []debate.Evidence{{Source: debate.SourceBacktest, RefID: "bt-42"}},
			Actions:  []debate.Action{debate.ActionOverrideRisk},
		})
		runner := &fakeTryRunner{}
		_, err := NewController(runner, &scriptedProposer{}, nil).WithCommittee(committeeWith(&c)).Run(ctx,
			Config{RunID: "run-violation", Description: "动量策略", MaxTries: 1})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "角色越界")
		assert.Contains(t, err.Error(), "override_risk")
	})

	t.Run("双方都带证据的未解分歧不能放行", func(t *testing.T) {
		c := conclusionWith(
			evidencedSupport(),
			debate.Argument{
				Role: debate.RoleAdversary, Claim: "OOS 窗口塌了", Stance: debate.StanceOppose,
				Evidence: []debate.Evidence{{Source: debate.SourceValidation, RefID: "verdict-9"}},
			},
		)
		_, err := newCtrl(committeeWith(&c)).Run(ctx,
			Config{RunID: "run-dispute", Description: "动量策略", MaxTries: 1})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "未解分歧")
	})

	t.Run("有证据的反对结论拒绝交付", func(t *testing.T) {
		c := conclusionWith(debate.Argument{
			Role: debate.RoleRisk, Claim: "回撤超出可承受范围", Stance: debate.StanceOppose,
			Evidence: []debate.Evidence{{Source: debate.SourceValidation, RefID: "verdict-11"}},
		})
		_, err := newCtrl(committeeWith(&c)).Run(ctx,
			Config{RunID: "run-oppose", Description: "动量策略", MaxTries: 1})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "结论为反对")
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
		_, err := newCtrl(committeeWith(&c)).Run(ctx,
			Config{RunID: "run-forged", Description: "动量策略", MaxTries: 1})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "结论含不合格论点")
		assert.Contains(t, err.Error(), "没有引用任何证据")
	})

	t.Run("未装配委员会是装配缺陷，不是没门槛", func(t *testing.T) {
		runner := &fakeTryRunner{}
		_, err := NewController(runner, &scriptedProposer{}, nil).WithCommittee(nil).Run(ctx,
			Config{RunID: "run-nowire", Description: "动量策略", MaxTries: 2})

		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrCommitteeNotWired))
		assert.Contains(t, err.Error(), "未装配")
		assert.Empty(t, runner.calls, "未装配就一次都不该跑")
	})

	t.Run("委员会没产出结论时按未开会处理，不得等于通过", func(t *testing.T) {
		runner := &fakeTryRunner{}
		out, err := NewController(runner, &scriptedProposer{}, nil).WithCommittee(committeeWith(nil)).Run(ctx,
			Config{RunID: "run-noconcl", Description: "动量策略", MaxTries: 1})

		require.Error(t, err, "未开会不是通过")
		assert.True(t, errors.Is(err, ErrDebateGateClosed))
		require.NotNil(t, out.Admission)
		assert.Equal(t, AdmissionNotConvened, out.Admission.State)
		assert.True(t, out.Admission.Skipped())
		assert.False(t, out.Admission.Passed(), "「跳过」不得被当成「通过」")
	})

	t.Run("零值 Admission 不是通过", func(t *testing.T) {
		var a Admission
		assert.False(t, a.Passed(), "零值不可能等于通过")
		assert.False(t, a.Skipped(), "零值也不该冒充「未开会」")
		assert.False(t, a.Valid(), "零值不是合法三态")
	})

	t.Run("产物被删掉后委员会判不了", func(t *testing.T) {
		// 真委员会 + 没有落库坐标的产物：回测引用与验证裁决都回查不到，
		// 结论必须变成「无法评估」，而不是照旧通过。
		out, err := NewController(noPersistedCoordinateRunner{}, &scriptedProposer{}, nil).Run(ctx,
			Config{RunID: "run-noprod", Description: "动量策略", MaxTries: 1})

		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrDebateGateClosed))
		assert.Contains(t, err.Error(), "证据不齐")
		assert.Contains(t, err.Error(), "回测结果引用")
		require.NotNil(t, out.Admission)
		assert.Equal(t, AdmissionRejected, out.Admission.State)
	})
}
