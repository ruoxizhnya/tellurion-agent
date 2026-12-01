package diag_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-agent/pkg/ai/client"
	"tellurion-agent/pkg/ai/debate"
	"tellurion-agent/pkg/ai/diag"
	"tellurion-agent/pkg/ai/intent"
	"tellurion-agent/pkg/ai/loop"
	"tellurion-agent/pkg/ai/pipeline"
	"tellurion-agent/pkg/ai/skill"
	"tellurion-agent/pkg/ai/tools"
)

// assertOwned 是本单的唯一判据动作：错误必须带三要素结构，且三要素都不为空、
// 不笼统。任何一条缺失，这个断言就红 —— 包括把文案改回「参数错误」的情形。
func assertOwned(t *testing.T, err error, wantOwner diag.Owner) *diag.Error {
	t.Helper()
	require.Error(t, err, "该出口必须 ok=false")
	require.NoError(t, diag.Validate(err), "错误三要素不合格：%v", err)

	var owned *diag.Error
	require.True(t, errors.As(err, &owned), "错误必须带三要素结构（真的错误类型）：%T %v", err, err)
	assert.Equal(t, wantOwner, owned.Owner(), "owner 点错了责任方：%v", err)
	assert.NotEmpty(t, owned.Subject(), "必须点名哪个字段 / 文件 / 产物")
	assert.NotEmpty(t, owned.Problem(), "必须说清缺什么或错在哪")
	assert.NotEmpty(t, owned.Remedy(), "必须给出下一步修法")
	return owned
}

// TestErrorOwnership 钉 E-V29-2：agent 侧五个面向使用者的错误出口
// （意图解析 / 工具入参 / 技能声明 / 回测拒绝 / 委员会拒绝）都必须点名
// ① 谁的问题 ② 具体缺什么 ③ 怎么修。
//
// 每个出口都用**生产入口**真跑一次拿到错误，而不是手动 new 一个错误类型：
// 只有这样，改坏某一处文案（例如改回「参数错误」）才会让这里红。
func TestErrorOwnership(t *testing.T) {
	ctx := context.Background()

	t.Run("意图解析：描述为空是用户输入问题", func(t *testing.T) {
		_, err := (&intent.Parser{}).Parse(ctx, "")
		owned := assertOwned(t, err, diag.OwnerUserInput)
		assert.Contains(t, owned.Subject(), "description", "要点名出问题的字段")
	})

	t.Run("意图解析：乱码要指出编码与重发办法", func(t *testing.T) {
		// 含 U+FFFD 的输入在入口即被拒：这是「用户输入」问题，修法是按 UTF-8 重发。
		_, err := (&intent.Parser{}).Parse(ctx, "策略"+string(rune(0xFFFD)))
		owned := assertOwned(t, err, diag.OwnerUserInput)
		assert.Contains(t, owned.Remedy(), "UTF-8", "修法必须能照做")
	})

	t.Run("工具入参：缺必填字段点名并给补法", func(t *testing.T) {
		err := tools.ValidateArgs("lookup",
			[]tools.Parameter{{Name: "symbol", Type: "string", Required: true}},
			map[string]interface{}{})
		owned := assertOwned(t, err, diag.OwnerUserInput)
		assert.Contains(t, owned.Subject(), `"symbol"`, "要点名缺的那个字段")
		assert.Contains(t, owned.Remedy(), "补上", "修法必须是下一步动作")
	})

	t.Run("技能声明：缺 Version 是策略定义问题", func(t *testing.T) {
		spec := skill.SkillSpec{Name: "momentum_backtest"}
		err := spec.Validate()
		owned := assertOwned(t, err, diag.OwnerStrategy)
		assert.Contains(t, owned.Subject(), "Version", "要点名声明里缺的字段")
	})

	t.Run("回测拒绝：drift 是平台配置问题且不可重试", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"commission_rate 声明 0.0003 实际 0.001","code":"locked_params_drift"}`))
		}))
		defer srv.Close()

		cl := client.NewBacktestClient(srv.URL, client.WithInsecureLoopback())
		_, err := cl.RunBacktest(ctx, client.BacktestRequest{
			Strategy:       "momentum",
			InitialCapital: 1_000_000,
			LockedParams:   &client.LockedParams{FillTiming: "next_open", SlippageRate: 0.001, CommissionRate: 0.0003},
		})
		owned := assertOwned(t, err, diag.OwnerPlatform)
		assert.Contains(t, owned.Subject(), "locked_params", "要点名对不上的那组字段")
		assert.Contains(t, owned.Problem(), "commission_rate", "core 的原因原文要带出")
		assert.True(t, errors.Is(err, client.ErrLockedParamsDrift), "三要素不能吃掉既有分类")
	})

	t.Run("委员会拒绝：结果为未过证据门槛且给出补证路径", func(t *testing.T) {
		out, err := loop.NewController(ownershipRunner{}, ownershipProposer{}, nil).
			WithCommittee(ownershipRejectingCommittee{}).
			Run(ctx, loop.Config{RunID: "run-error-ownership", Description: "动量策略", MaxTries: 1})

		require.NotNil(t, out, "拒绝的是交付，不是事实：尝试结果仍应返回")
		owned := assertOwned(t, err, diag.OwnerStrategy)
		assert.Contains(t, owned.Problem(), "不予交付")
		assert.Contains(t, owned.Remedy(), "证据", "修法必须指向缺的那类证据")
		require.NotNil(t, out.Admission)
		assert.Equal(t, loop.AdmissionRejected, out.Admission.State)
	})
}

// ownershipRunner 跑一次「有回测结果」的尝试，让委员会有产物可审。
type ownershipRunner struct{}

func (ownershipRunner) Execute(context.Context, string, pipeline.BacktestRunner) (*pipeline.Result, error) {
	return &pipeline.Result{
		Status:         pipeline.StageComplete,
		BacktestResult: &domain.BacktestResult{SharpeRatio: 1.1},
	}, nil
}

// ownershipProposer 永远给同一组参数：用例只需要一次尝试。
type ownershipProposer struct{}

func (ownershipProposer) Suggest([]loop.Observation) loop.Suggestion {
	return loop.Suggestion{Params: map[string]interface{}{"lookback_days": 20}}
}

// ownershipRejectingCommittee 给出「无法评估」的结论：没有可引用的证据，
// 门槛必须拒绝交付。
type ownershipRejectingCommittee struct{}

func (ownershipRejectingCommittee) Convene(debate.Docket) *debate.Conclusion {
	return &debate.Conclusion{
		Verdict: debate.VerdictInconclusive,
		Reason:  "缺少 OOS 结论与因子证据，无法评估",
	}
}
