package research

import (
	"encoding/json"
	"strings"
	"testing"
)

// 一条合法的落库坐标（契约形状）。
const validContextJSON = `{"protocol_ref":{"protocol_id":"c2-stack-ok","version":"v1","content_hash":"` +
	`0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},` +
	`"trial_id":"0123456789abcdef0123456789abcdef","registration_mode":"retrospective_replay",` +
	`"evidence_eligibility":"research_only"}`

// TestConsume_Present：合法坐标 ⇒ present + 契约类型 + 可晋级。
func TestConsume_Present(t *testing.T) {
	got := Consume(json.RawMessage(validContextJSON), true)
	if got.State != ContextPresent {
		t.Fatalf("want present, got %q（reason=%q）", got.State, got.Reason)
	}
	if got.Context == nil || got.Context.TrialID != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("坐标必须解出来：%+v", got.Context)
	}
	if !got.Promotable() {
		t.Fatal("present 的坐标必须可晋级")
	}
}

// TestConsume_AbsentIsLegacyUnfrozen：键不存在 ⇒ legacy_unfrozen，且**不**是
// 「空坐标」—— 旧轮次不写 research_context，缺键是它的合法形态。
func TestConsume_AbsentIsLegacyUnfrozen(t *testing.T) {
	got := Consume(nil, false)
	if got.State != ContextLegacyUnfrozen {
		t.Fatalf("want legacy_unfrozen, got %q", got.State)
	}
	if got.Context != nil {
		t.Fatal("legacy 不得凭空造一个坐标")
	}
	if got.Promotable() {
		t.Fatal("legacy/unfrozen 不可晋级")
	}
}

// TestConsume_InvalidIsNotDowngradedToLegacy：键存在但读不懂 ⇒ invalid，
// 原文进 Reason。**不得**降级成 legacy_unfrozen —— 那会把账本漂移藏起来。
func TestConsume_InvalidIsNotDowngradedToLegacy(t *testing.T) {
	cases := map[string]string{
		"未知字段":            `{"protocol_ref":{"protocol_id":"c2-stack-ok","version":"v1","content_hash":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},"trial_id":"0123456789abcdef0123456789abcdef","registration_mode":"retrospective_replay","evidence_eligibility":"research_only","conclusion":"passed"}`,
		"trial_id 非 32 位": `{"protocol_ref":{"protocol_id":"c2-stack-ok","version":"v1","content_hash":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},"trial_id":"short","registration_mode":"retrospective_replay","evidence_eligibility":"research_only"}`,
		"词表越界":            `{"protocol_ref":{"protocol_id":"c2-stack-ok","version":"v1","content_hash":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},"trial_id":"0123456789abcdef0123456789abcdef","registration_mode":"legacy_unfrozen","evidence_eligibility":"research_only"}`,
		"缺 protocol_ref":  `{"trial_id":"0123456789abcdef0123456789abcdef","registration_mode":"retrospective_replay","evidence_eligibility":"research_only"}`,
	}
	for name, raw := range cases {
		got := Consume(json.RawMessage(raw), true)
		if got.State != ContextInvalid {
			t.Errorf("%s：want invalid, got %q", name, got.State)
		}
		if got.Reason == "" {
			t.Errorf("%s：invalid 必须带契约原文", name)
		}
		if got.Promotable() {
			t.Errorf("%s：invalid 不可晋级", name)
		}
	}
}

// TestConsume_PresentKeyWithEmptyBodyIsInvalid：键存在但内容为空 / null ⇒ invalid，
// 不是 legacy（键在，就说明这一行**声称**自己有坐标）。
func TestConsume_PresentKeyWithEmptyBodyIsInvalid(t *testing.T) {
	for name, raw := range map[string]string{"空": "", "null": "null"} {
		got := Consume(json.RawMessage(raw), true)
		if got.State != ContextInvalid {
			t.Errorf("%s：want invalid, got %q（reason=%q）", name, got.State, got.Reason)
		}
		if !strings.Contains(got.Reason, "research_context") {
			t.Errorf("%s：reason 应点名 research_context，got %q", name, got.Reason)
		}
	}
}
