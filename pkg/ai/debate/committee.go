package debate

import (
	"fmt"
	"strings"
)

// Docket 是委员会开会的案卷：本轮**已经产出**的产物引用。
//
// 它刻意只收坐标，不收任何「模型认为」的叙述 —— 委员会能说的每一句话都必须能
// 顺着这些 RefID 回到产物。字段为 nil/空 = 那份产物不存在（不是「没问题」）。
//
// 为什么案卷由调用方（loop）组装：证据从哪来是装配层的事（实验行 ID、验证裁决、
// 因子声明），委员会自己不去猜、不去查库 —— 这样「委员会说了什么」永远等于
// 「案卷里有什么」，不可能出现一轮没跑却有结论的情况。
type Docket struct {
	Topic string
	// Backtest 是回测结果引用（SourceBacktest）。RefID 指向 core 的回测作业或
	// 落库的实验行坐标。
	Backtest *Evidence
	// Validation 是验证器裁决引用（SourceValidation）。RefID 指向随实验行落库的
	// 裁决坐标。
	Validation *Evidence
	// OOS 是样本外结论引用（SourceValidation，walk-forward 报告）。
	//
	// 本仓探索链路不产出真 OOS 报告（工具层不代填 purge/embargo），所以生产上
	// 这个字段是 nil —— 那是「没有 OOS 结论」，如实记缺席，不拿验证裁决冒充。
	OOS *Evidence
	// Factors 是因子证据引用（SourceFactor）：候选实际声明的因子/指标。
	Factors []Evidence
	// Notes 是装配层明知缺席的说明（缺什么、为什么缺）。它只进结论理由，
	// 不改变裁定 —— 理由可读比一个干净的数字重要。
	Notes []string
}

// Committee 是交易委员会的常设编制：分析师 / 风控 / 反方三席，主席只收结论。
//
// 它是纯函数式的：不调模型、不读时钟、不查库。三个席位各自只凭**对应那类产物**
// 发言；拿不到就闭嘴（论点按无证据被剔除），绝不拿「没查」当「没问题」。
//
// 委员会裁定的语义要说清：`VerdictSupport` 表示「这批证据齐备且可回查，可以继续」，
// 不表示「策略可以下注」—— 决策权仍在人手里（与验证器链同一口径）。
type Committee struct{}

// requiredEvidence 是下结论必需的证据名（用于理由点名）。
//
// 因子证据不在必需之列：候选有没有声明因子取决于意图解析抽没抽到指标，把它当
// 必需会让「解析器没抽到」冒充「证据缺失」，拒绝理由就不可信了。声明了因子却
// 拿不出引用时，反方席按无证据被剔除，结论里看得见这一席缺席。
var requiredEvidence = []string{"回测结果引用", "验证裁决"}

// Convene 依据案卷开会并给出结论。
//
// 规则（与 Record.Conclude 叠加，不替换）：
//  1. 三个席位只凭案卷里**通过校验**的引用发言；缺的那席不进结论、不计票；
//  2. 必需证据缺任何一项 ⇒ 结论强制 VerdictInconclusive —— 「无法评估」不是
//     「通过」，上层据此拒绝；
//  3. 案卷里的 Notes 原样进结论理由，缺什么、为什么缺都留在纸上。
func (Committee) Convene(d Docket) *Conclusion {
	topic := strings.TrimSpace(d.Topic)
	var (
		args    []Argument
		missing []string
	)

	// 分析师席：回测结果引用。
	if ev, ok := usableEvidence(d.Backtest); ok {
		args = append(args, Argument{
			Role:     RoleAnalyst,
			Claim:    fmt.Sprintf("回测产物 %s 可回查（%s）", ev.RefID, ev.Digest),
			Stance:   StanceSupport,
			Evidence: []Evidence{ev},
		})
	} else {
		args = append(args, Argument{
			Role: RoleAnalyst, Claim: "回测结果支持继续这个方向", Stance: StanceSupport,
		})
	}

	// 风控席：验证裁决（+ 有真 OOS 结论时再来一条）。
	if ev, ok := usableEvidence(d.Validation); ok {
		args = append(args, Argument{
			Role:     RoleRisk,
			Claim:    fmt.Sprintf("验证裁决 %s 已登记（%s）", ev.RefID, ev.Digest),
			Stance:   StanceSupport,
			Evidence: []Evidence{ev},
		})
	} else {
		args = append(args, Argument{
			Role: RoleRisk, Claim: "验证裁决未否决该候选", Stance: StanceSupport,
		})
	}
	if ev, ok := usableEvidence(d.OOS); ok {
		args = append(args, Argument{
			Role:     RoleRisk,
			Claim:    fmt.Sprintf("样本外结论 %s 已登记（%s）", ev.RefID, ev.Digest),
			Stance:   StanceSupport,
			Evidence: []Evidence{ev},
		})
	}

	// 反方席：因子证据。
	factors := usableEvidenceList(d.Factors)
	if len(factors) > 0 {
		args = append(args, Argument{
			Role:     RoleAdversary,
			Claim:    "因子证据可回查：" + joinEvidenceRefs(factors),
			Stance:   StanceSupport,
			Evidence: factors,
		})
	} else {
		args = append(args, Argument{
			Role: RoleAdversary, Claim: "因子证据在位", Stance: StanceSupport,
		})
	}

	rec := &Record{Topic: topic, Arguments: args}
	c := rec.Conclude()

	// 必需证据逐项核对：缺席即「无法评估」，不是「通过」。
	if _, ok := usableEvidence(d.Backtest); !ok {
		missing = append(missing, requiredEvidence[0])
	}
	if _, ok := usableEvidence(d.Validation); !ok {
		missing = append(missing, requiredEvidence[1])
	}
	var reasons []string
	if len(missing) > 0 {
		c.Verdict = VerdictInconclusive
		reasons = append(reasons, "证据不齐："+strings.Join(missing, "、")+"（引用的产物无法回查，不能下结论）")
	}
	reasons = append(reasons, trimmedNotes(d.Notes)...)
	if len(reasons) > 0 {
		if c.Reason != "" {
			c.Reason += "；"
		}
		c.Reason += strings.Join(reasons, "；")
	}
	return &c
}

// usableEvidence 判定一条引用能否作为委员会的证据。
//
// 判据不是「字段非空」，而是「能回查」：RefID 必须非空，且必须过 Evidence.Validate
// —— 模型自述、未知来源、只有摘要没有引用的一律不算。
func usableEvidence(e *Evidence) (Evidence, bool) {
	if e == nil {
		return Evidence{}, false
	}
	if err := e.Validate(); err != nil {
		return Evidence{}, false
	}
	if strings.TrimSpace(e.RefID) == "" {
		return Evidence{}, false
	}
	return *e, true
}

func usableEvidenceList(in []Evidence) []Evidence {
	out := make([]Evidence, 0, len(in))
	for i := range in {
		if ev, ok := usableEvidence(&in[i]); ok {
			out = append(out, ev)
		}
	}
	return out
}

func joinEvidenceRefs(evs []Evidence) string {
	parts := make([]string, 0, len(evs))
	for _, ev := range evs {
		parts = append(parts, string(ev.Source)+":"+ev.RefID)
	}
	return strings.Join(parts, "、")
}

func trimmedNotes(notes []string) []string {
	out := make([]string, 0, len(notes))
	for _, n := range notes {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out
}
