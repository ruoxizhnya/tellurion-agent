package debate

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCommittee_证据齐全才放行 钉 V-41 生产接线：委员会只按案卷里的真实产物
// 发言，三个席位到齐才给 support。
func TestCommittee_证据齐全才放行(t *testing.T) {
	d := Docket{
		Topic: "动量策略 lookback=20",
		Backtest: &Evidence{
			Source: SourceBacktest, RefID: "backtest:job-7", Digest: "sharpe=1.32 periods=180",
		},
		Validation: &Evidence{
			Source: SourceValidation, RefID: "verdict:experiment:11", Digest: "probability=0.62 blocking=1",
		},
		Factors: []Evidence{
			{Source: SourceFactor, RefID: "experiment:11#factors", Digest: "indicators=ma,volume"},
		},
	}

	c := Committee{}.Convene(d)
	require.NotNil(t, c)
	assert.Equal(t, VerdictSupport, c.Verdict)
	assert.Equal(t, 3, c.Votes.Support)
	assert.Len(t, c.Admitted, 3, "三席都该带着证据进结论")
	assert.Empty(t, c.Reason, "证据齐备时不该有「证据不齐」的理由")
	// 结论证据必须指回来路：三条引用各自可查到来源与坐标。
	require.Len(t, c.Evidence, 3)
	for _, ev := range c.Evidence {
		assert.NoError(t, ev.Validate())
		assert.NotEmpty(t, ev.RefID)
	}
}

// TestCommittee_删掉产物就判不了 是用户点名的那条判据：
// 同一套规则下，产物一旦不在案卷里，结论必须变成「无法评估」而不是照旧通过。
func TestCommittee_删掉产物就判不了(t *testing.T) {
	d := Docket{
		Topic:      "动量策略",
		Backtest:   &Evidence{Source: SourceBacktest, RefID: "backtest:job-7", Digest: "sharpe=1.32"},
		Validation: &Evidence{Source: SourceValidation, RefID: "verdict:experiment:11", Digest: "probability=0.62"},
	}
	require.Equal(t, VerdictSupport, Committee{}.Convene(d).Verdict, "前置：产物在时是 support")

	// 把回测产物删掉。
	d.Backtest = nil
	c := Committee{}.Convene(d)
	assert.Equal(t, VerdictInconclusive, c.Verdict, "回测产物不在，就不能下结论")
	assert.Contains(t, c.Reason, "证据不齐")
	assert.Contains(t, c.Reason, "回测结果引用")

	// 再把验证裁决也删掉。
	d.Validation = nil
	c = Committee{}.Convene(d)
	assert.Equal(t, VerdictInconclusive, c.Verdict)
	assert.Contains(t, c.Reason, "回测结果引用")
	assert.Contains(t, c.Reason, "验证裁决")
}

// TestCommittee_坐标被抹掉不算证据：字段还在但 RefID 为空 = 回查不到，
// 与「没有产物」同等对待。光看字段非空会让空引用混进结论。
func TestCommittee_坐标被抹掉不算证据(t *testing.T) {
	d := Docket{
		Topic:      "动量策略",
		Backtest:   &Evidence{Source: SourceBacktest, RefID: "   ", Digest: "sharpe=1.32"},
		Validation: &Evidence{Source: SourceValidation, RefID: "verdict:experiment:11", Digest: "probability=0.62"},
	}
	c := Committee{}.Convene(d)
	assert.Equal(t, VerdictInconclusive, c.Verdict)
	assert.Contains(t, c.Reason, "回测结果引用")
}

// TestCommittee_模型自述不是证据：SourceModelClaim 单列拒绝，不因为它出现在
// 案卷里就变成一条证据。
func TestCommittee_模型自述不是证据(t *testing.T) {
	d := Docket{
		Topic:      "动量策略",
		Backtest:   &Evidence{Source: SourceModelClaim, RefID: "llm-said-so"},
		Validation: &Evidence{Source: SourceValidation, RefID: "verdict:experiment:11"},
	}
	c := Committee{}.Convene(d)
	assert.Equal(t, VerdictInconclusive, c.Verdict)
	assert.Contains(t, c.Reason, "回测结果引用")
}

// TestCommittee_因子席缺席如实记但不冒充证据：候选没声明因子时反方席闭嘴
// （论点被剔除），结论里看得见这一席缺席，而不是拿「没查」当「没问题」。
func TestCommittee_因子席缺席如实记(t *testing.T) {
	d := Docket{
		Topic:      "动量策略",
		Backtest:   &Evidence{Source: SourceBacktest, RefID: "backtest:job-7"},
		Validation: &Evidence{Source: SourceValidation, RefID: "verdict:experiment:11"},
	}
	c := Committee{}.Convene(d)
	assert.Equal(t, VerdictSupport, c.Verdict, "因子不是必需证据，缺席不否掉结论")
	assert.Len(t, c.Admitted, 2)
	var adversaryDropped bool
	for _, dr := range c.Dropped {
		if dr.Role == RoleAdversary {
			adversaryDropped = true
			assert.Equal(t, DropNoEvidence, dr.Kind)
		}
	}
	assert.True(t, adversaryDropped, "缺席的席位要留在纸上")
}

// TestCommittee_装配层的缺席说明进理由：缺什么、为什么缺要说清，
// 不能只有一个干净的数字。
func TestCommittee_装配层缺席说明进理由(t *testing.T) {
	d := Docket{
		Topic:      "动量策略",
		Backtest:   &Evidence{Source: SourceBacktest, RefID: "backtest:job-7"},
		Validation: &Evidence{Source: SourceValidation, RefID: "verdict:experiment:11"},
		Notes:      []string{"候选没有声明因子/指标（意图解析未抽到），因子席按缺席记"},
	}
	c := Committee{}.Convene(d)
	assert.Equal(t, VerdictSupport, c.Verdict)
	assert.Contains(t, c.Reason, "意图解析未抽到")
}
