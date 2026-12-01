package debate

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

var (
	// ErrMissingEvidence 是论点没带（有效）证据。这是 V-41 的要害：没有证据
	// 引用的论点不得进入结论 —— 「模型说了」不是证据。
	ErrMissingEvidence = errors.New("debate: 论点缺少证据引用")
	// ErrModelClaimIsNotEvidence 是拿模型自述当证据。
	ErrModelClaimIsNotEvidence = errors.New("debate: 模型自述不能作为证据")
	// ErrUnknownEvidenceSource 是来源类别不在登记表里。
	ErrUnknownEvidenceSource = errors.New("debate: 未知证据来源")
	// ErrEmptyClaim 是空论点。
	ErrEmptyClaim = errors.New("debate: 论点为空白")
	// ErrBadStance 是立场值不合法（不是 support 也不是 oppose）。
	ErrBadStance = errors.New("debate: 立场取值不合法")
)

// EvidenceSource 是证据的来源类别。
type EvidenceSource string

const (
	// SourceExperiment 是实验日志行（ai.experiments）。
	SourceExperiment EvidenceSource = "experiment"
	// SourceBacktest 是回测结果。
	SourceBacktest EvidenceSource = "backtest"
	// SourceValidation 是验证器（P2-9）的裁决或其中某一维。
	SourceValidation EvidenceSource = "validation"
	// SourceMarketData 是行情/成分股等数据读面。
	SourceMarketData EvidenceSource = "market_data"
	// SourceMemory 是经验库条目（V-41 P4）。
	SourceMemory EvidenceSource = "memory"
	// SourceHumanDecision 是人类裁决记录。
	SourceHumanDecision EvidenceSource = "human_decision"
	// SourceFactor 是因子证据（因子的假设来源 / 候选实际使用的因子与指标）。
	//
	// 它单列而不并进 SourceMarketData：行情读面回答「数据有没有」，因子账本回答
	// 「这个因子凭什么该有效」。把两者混成一个来源，结论里就看不出差别了。
	SourceFactor EvidenceSource = "factor"

	// SourceModelClaim 是模型自述 —— 显式登记**不是**证据。
	//
	// 把它写进枚举而不是「直接拒绝未知值」，是为了让「模型说这个策略能赚」
	// 这种输入得到一条点名理由，而不是一条含糊的「来源非法」。
	SourceModelClaim EvidenceSource = "model_claim"
)

// evidenceSources 是允许作为证据的来源表（fail-closed：不在表里即不算证据）。
var evidenceSources = map[EvidenceSource]bool{
	SourceExperiment:    true,
	SourceBacktest:      true,
	SourceValidation:    true,
	SourceMarketData:    true,
	SourceMemory:        true,
	SourceHumanDecision: true,
	SourceFactor:        true,
}

// Evidence 是一条可追溯的证据引用。
//
// RefID 必须指向一个能被独立查证的产物（实验行 ID、回测 ID、验证裁决坐标、
// 记忆条目 ID）。Digest 是可选的数值/窗口摘要，用来让结论本身可读，但它不
// 替代 RefID —— 只有摘要没有引用的「证据」无法回查。
type Evidence struct {
	Source EvidenceSource `json:"source"`
	RefID  string         `json:"ref_id"`
	Digest string         `json:"digest,omitempty"`
}

// Validate 判定这条引用能否当证据用。
func (e Evidence) Validate() error {
	if e.Source == SourceModelClaim {
		return ErrModelClaimIsNotEvidence
	}
	if !evidenceSources[e.Source] {
		return fmt.Errorf("%w: %q", ErrUnknownEvidenceSource, e.Source)
	}
	if strings.TrimSpace(e.RefID) == "" {
		return fmt.Errorf("%w: 来源 %q 缺引用 ID", ErrMissingEvidence, e.Source)
	}
	return nil
}

// Stance 是论点对提案的立场。
type Stance string

const (
	// StanceSupport 支持提案。
	StanceSupport Stance = "support"
	// StanceOppose 反对提案。
	StanceOppose Stance = "oppose"
)

// Argument 是一个角色的一条论点。
//
// Actions 是「这条论点要求的动作」。正常情况下是 claim/challenge/veto；
// 一旦出现执行类动作（覆盖风控 / 下单 / 改限额），整条论点被拒绝并进
// Dropped —— 对外的结论里不会留下它，但越界记录本身留着。
type Argument struct {
	Role     Role       `json:"role"`
	Claim    string     `json:"claim"`
	Stance   Stance     `json:"stance"`
	Evidence []Evidence `json:"evidence"`
	Actions  []Action   `json:"actions,omitempty"`
}

// DropKind 是一条论点被剔除的原因分类（结构化，供 UI 与门槛判定）。
type DropKind string

const (
	DropEmptyClaim      DropKind = "empty_claim"
	DropBadStance       DropKind = "bad_stance"
	DropUnknownRole     DropKind = "unknown_role"
	DropRoleOutOfBounds DropKind = "role_out_of_bounds"
	DropNoEvidence      DropKind = "no_evidence"
	DropModelClaim      DropKind = "model_claim"
	DropUnknownSource   DropKind = "unknown_evidence_source"
	DropEvidenceNoRefID DropKind = "evidence_without_ref_id"
)

// Dropped 是一条没能进入结论的论点及其理由。
type Dropped struct {
	Index  int      `json:"index"`
	Role   Role     `json:"role"`
	Claim  string   `json:"claim"`
	Kind   DropKind `json:"kind"`
	Reason string   `json:"reason"`
}

// Position 是结论里的一方立场（角色 + 论点 + 该论点的证据）。
type Position struct {
	Role     Role       `json:"role"`
	Claim    string     `json:"claim"`
	Evidence []Evidence `json:"evidence"`
}

// Disagreement 是一处结构化分歧。
//
// 它记录「谁站在哪边、各自拿什么证据」，而不是一句「存在分歧」。双方的
// 证据都进 Unresolved 条目时，结论不能单方面宣布胜出 —— 这正是 V-41 要求
// 分歧可被机器消费的原因。
type Disagreement struct {
	Topic      string     `json:"topic"`
	Support    []Position `json:"support"`
	Oppose     []Position `json:"oppose"`
	Unresolved bool       `json:"unresolved"`
	Reason     string     `json:"reason,omitempty"`
}

// Vote 是计票结果。Abstain 是被剔除的论点条数（它们没有投票资格）。
type Vote struct {
	Support int `json:"support"`
	Oppose  int `json:"oppose"`
	Abstain int `json:"abstain"`
}

// Verdict 是结论的裁定。
type Verdict string

const (
	// VerdictSupport 表示带证据的支持票多于反对票。
	VerdictSupport Verdict = "support"
	// VerdictOppose 表示带证据的反对票多于支持票。
	VerdictOppose Verdict = "oppose"
	// VerdictInconclusive 表示没有足够证据下结论（不是「通过」）。
	VerdictInconclusive Verdict = "inconclusive"
)

// Conclusion 是一次辩论的结构化产出。
//
// Admitted 只含带有效证据、且角色与动作合法的论点；Dropped 逐条说明其余的
// 为什么没进结论。Evidence 是 Admitted 引用的去重并集 —— 结论必须能顺着
// 它回到产物，而不是回到某句「模型说」。
type Conclusion struct {
	Topic         string         `json:"topic"`
	Verdict       Verdict        `json:"verdict"`
	Votes         Vote           `json:"votes"`
	Admitted      []Argument     `json:"admitted"`
	Dropped       []Dropped      `json:"dropped,omitempty"`
	Evidence      []Evidence     `json:"evidence"`
	Disagreements []Disagreement `json:"disagreements,omitempty"`
	Reason        string         `json:"reason,omitempty"`
}

// HasUnresolvedDisagreement 报告是否存在「双方都带证据」的分歧。
func (c Conclusion) HasUnresolvedDisagreement() bool {
	for _, d := range c.Disagreements {
		if d.Unresolved {
			return true
		}
	}
	return false
}

// RoleViolations 返回被拒的越界论点（按 Dropped 顺序）。
func (c Conclusion) RoleViolations() []Dropped {
	out := make([]Dropped, 0, 1)
	for _, d := range c.Dropped {
		if d.Kind == DropRoleOutOfBounds {
			out = append(out, d)
		}
	}
	return out
}

// Record 是一场辩论的输入：围绕一个议题的若干论点。
type Record struct {
	// Topic 是议题（例如某个候选策略的身份或描述）。它进结论与分歧条目，
	// 让「这几条证据在支持/反对什么」自带主语。
	Topic     string     `json:"topic"`
	Arguments []Argument `json:"arguments"`
}

// Validate 校验单条论点能否作为结论的一部分（与 `Record.Admit` 同一套规则）。
//
// 它存在的理由是消费端：结论可能由 JSON 直接解出来，而不是经 Conclude 生成。
// 只信 `Admitted` 字段等于让「没有证据的论点」绕过本包唯一的证据闸门。
func (a Argument) Validate() error {
	_, err := admitArgument(a)
	return err
}

// Admit 判定单条论点能否进入结论。能则返回 nil。
//
// 判定顺序有意固定：先看观点本身是否成形（空论点 / 坏立场），再看角色与
// 动作，最后看证据。这样一条越界论点的拒绝理由永远是「角色越界」，不会被
// 「证据缺失」掩盖 —— 前者是安全问题，后者是质量问题。
func (r *Record) Admit(a Argument) (DropKind, error) { return admitArgument(a) }

func admitArgument(a Argument) (DropKind, error) {
	if strings.TrimSpace(a.Claim) == "" {
		return DropEmptyClaim, ErrEmptyClaim
	}
	if a.Stance != StanceSupport && a.Stance != StanceOppose {
		return DropBadStance, fmt.Errorf("%w: %q", ErrBadStance, a.Stance)
	}
	if err := a.Role.Authorize(ActionClaim); err != nil {
		if errors.Is(err, ErrUnknownRole) {
			return DropUnknownRole, err
		}
		return DropRoleOutOfBounds, err
	}
	for _, act := range a.Actions {
		if err := a.Role.Authorize(act); err != nil {
			if errors.Is(err, ErrUnknownRole) {
				return DropUnknownRole, err
			}
			return DropRoleOutOfBounds, err
		}
	}
	if len(a.Evidence) == 0 {
		return DropNoEvidence, fmt.Errorf("%w: 角色 %q 的论点 %q 没有引用任何证据",
			ErrMissingEvidence, a.Role, a.Claim)
	}
	for _, ev := range a.Evidence {
		err := ev.Validate()
		switch {
		case err == nil:
			continue
		case errors.Is(err, ErrModelClaimIsNotEvidence):
			return DropModelClaim, err
		case errors.Is(err, ErrUnknownEvidenceSource):
			return DropUnknownSource, err
		default:
			return DropEvidenceNoRefID, err
		}
	}
	return "", nil
}

// Conclude 把辩论记录折成结构化结论。它是纯函数：不改 Record，不读时钟。
//
// 规则（V-41 判据）：
//  1. 没有证据引用的论点**不进结论、不计票**，只进 Dropped；
//  2. 结论的证据只来自 Admitted，按来源+引用 ID 去重；
//  3. 没有一条带证据的论点 ⇒ VerdictInconclusive（不是通过）；
//  4. 支持与反对都有带证据的论点 ⇒ 记一条 Unresolved 分歧，双方位置与证据
//     原样保留。
func (r *Record) Conclude() Conclusion {
	c := Conclusion{Topic: r.Topic, Admitted: make([]Argument, 0, len(r.Arguments))}
	positions := map[Stance][]Position{}

	for i, a := range r.Arguments {
		kind, err := r.Admit(a)
		if err != nil {
			c.Dropped = append(c.Dropped, Dropped{
				Index: i, Role: a.Role, Claim: a.Claim, Kind: kind, Reason: err.Error(),
			})
			continue
		}
		c.Admitted = append(c.Admitted, a)
		pos := Position{Role: a.Role, Claim: a.Claim, Evidence: append([]Evidence(nil), a.Evidence...)}
		positions[a.Stance] = append(positions[a.Stance], pos)
		switch a.Stance {
		case StanceSupport:
			c.Votes.Support++
		case StanceOppose:
			c.Votes.Oppose++
		}
	}
	c.Votes.Abstain = len(c.Dropped)

	// 结论证据 = Admitted 的证据并集（去重、定序）。
	seen := map[Evidence]bool{}
	for _, a := range c.Admitted {
		for _, ev := range a.Evidence {
			if seen[ev] {
				continue
			}
			seen[ev] = true
			c.Evidence = append(c.Evidence, ev)
		}
	}
	sort.Slice(c.Evidence, func(i, j int) bool {
		if c.Evidence[i].Source != c.Evidence[j].Source {
			return c.Evidence[i].Source < c.Evidence[j].Source
		}
		if c.Evidence[i].RefID != c.Evidence[j].RefID {
			return c.Evidence[i].RefID < c.Evidence[j].RefID
		}
		return c.Evidence[i].Digest < c.Evidence[j].Digest
	})

	if len(positions[StanceSupport]) > 0 && len(positions[StanceOppose]) > 0 {
		c.Disagreements = append(c.Disagreements, Disagreement{
			Topic:      r.Topic,
			Support:    positions[StanceSupport],
			Oppose:     positions[StanceOppose],
			Unresolved: true,
			Reason: fmt.Sprintf("双方都带证据：支持 %d 条 / 反对 %d 条，结论不能单方面宣布胜出",
				len(positions[StanceSupport]), len(positions[StanceOppose])),
		})
	}

	switch {
	case len(c.Admitted) == 0:
		c.Verdict = VerdictInconclusive
		c.Reason = fmt.Sprintf("没有任何带证据的论点进入结论（%d 条被剔除）", len(c.Dropped))
	case c.Votes.Support > c.Votes.Oppose:
		c.Verdict = VerdictSupport
	case c.Votes.Oppose > c.Votes.Support:
		c.Verdict = VerdictOppose
	default:
		c.Verdict = VerdictInconclusive
		c.Reason = fmt.Sprintf("支持与反对票相等（%d:%d），不能下结论", c.Votes.Support, c.Votes.Oppose)
	}
	return c
}
