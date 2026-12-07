package research

import (
	"bytes"
	"encoding/json"

	studied "github.com/ruoxizhnya/tellurion-contracts/research"
)

// 研究坐标读面的三态（V3.0 M0 · agent 侧 ResearchContext 消费）。
//
// 为什么必须是三态而不是 bool：读回一行时「没有坐标」与「坐标读不懂」是两件
// 不同的事 —— 前者是 legacy/unfrozen 的合法形态（不可晋级，但历史可读），
// 后者是账本漂移，必须可见。把两者合并成一个「没有」会让漂移静默通过。
const (
	// ContextPresent 键存在且经契约严格解码 + Validate 通过。
	ContextPresent = "present"
	// ContextLegacyUnfrozen 键不存在：这一行是 legacy/unfrozen 轮次。
	ContextLegacyUnfrozen = LegacyUnfrozen
	// ContextInvalid 键存在但解码/校验失败：账本漂移，原文进 Reason。
	ContextInvalid = "invalid"
)

// Consumed 是一次尝试的研究坐标消费结果。
type Consumed struct {
	// State 是三态之一（ContextPresent / ContextLegacyUnfrozen / ContextInvalid）。
	State string
	// Context 只在 State=present 时非 nil。
	Context *studied.ResearchContext
	// Reason 在 State=invalid 时带契约原文；其余为空。
	Reason string
}

// Promotable 报告这次尝试是否具备晋级资格。
//
// 只有 present 的坐标才具备：legacy/unfrozen 按设计 §7.4「保持现有行为但不可
// 晋级」；invalid 更不能晋级 —— 坐标读不懂意味着这一行不能被当成冻结证据。
func (c Consumed) Promotable() bool { return c.State == ContextPresent }

// Consume 消费一行落库的研究坐标。
//
// 判定全部委托契约：`studied.ParseResearchContext` 做严格解码（未知字段拒绝）
// + `Validate()`（protocol_ref 三元组 / trial_id 32 位小写 hex / M0 词表）。
// 本包不自己解 JSON、不自己判枚举，也不重算 canonical/hash。
//
// present=false ⇒ legacy_unfrozen（不是「空坐标」，更不是 frozen）。
func Consume(raw json.RawMessage, present bool) Consumed {
	if !present {
		return Consumed{State: ContextLegacyUnfrozen}
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		// 键在但内容是空 / null：这一行**声称**自己有坐标，不能当成 legacy。
		return Consumed{State: ContextInvalid, Reason: "research_context 键存在但内容为空"}
	}
	rc, err := studied.ParseResearchContext(trimmed)
	if err != nil {
		return Consumed{State: ContextInvalid, Reason: err.Error()}
	}
	return Consumed{State: ContextPresent, Context: &rc}
}
