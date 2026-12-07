package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	studied "github.com/ruoxizhnya/tellurion-contracts/research"
	"github.com/ruoxizhnya/tellurion-contracts/run"
)

const testTrialID = "33333333333333333333333333333333"

func numScalar(t *testing.T, v float64) studied.Scalar {
	t.Helper()
	s, err := studied.NewNumberScalar(v)
	if err != nil {
		t.Fatalf("NewNumberScalar(%v): %v", v, err)
	}
	return s
}

func fixtureUniverse(t *testing.T) *studied.UniverseSpec {
	t.Helper()
	u := studied.UniverseSpec{
		UniverseID:          "u-csi300-50",
		Version:             studied.VersionV1,
		MembershipRule:      studied.MembershipExplicitSymbols,
		EffectiveStart:      "2025-01-02",
		EffectiveEnd:        "2026-11-13",
		Symbols:             []string{"000001.SZ", "600000.SH"},
		ListingAgeRule:      "at least 120 trading days before a fold starts",
		SuspensionRule:      "use last tradable close",
		STRule:              "exclude ST names at the fold start",
		LiquidityRule:       "20-day median turnover >= 10m CNY",
		PriceRule:           "exclude limit-up/limit-down fills",
		DelistingRule:       "force exit on the last tradable day",
		CorporateActionRule: "adjust prices with the core ledger",
		Members: []studied.UniverseMember{
			{Symbol: "000001.SZ", InclusionReason: "survivor", SourceRef: "fixture#000001.SZ", ListedOn: "1991-04-03"},
			{Symbol: "600000.SH", InclusionReason: "survivor", SourceRef: "fixture#600000.SH", ListedOn: "1999-11-10"},
		},
		PITAssertion:        studied.PITNotAsserted,
		RegistrationMode:    studied.RegistrationRetrospectiveReplay,
		EvidenceEligibility: studied.EvidenceResearchOnly,
	}
	h, err := u.Hash()
	if err != nil {
		t.Fatalf("universe Hash: %v", err)
	}
	u.ContentHash = h
	if err := u.Validate(); err != nil {
		t.Fatalf("fixture universe: %v", err)
	}
	return &u
}

func fixtureProtocol(t *testing.T, u *studied.UniverseSpec) *studied.ResearchProtocol {
	t.Helper()
	p := studied.ResearchProtocol{
		ProtocolID: "rp-momentum",
		Version:    studied.VersionV1,
		ResearchRef: studied.SpecRef{
			ID: "e-v44-2-momentum", Version: studied.VersionV1,
			ContentHash: strings.Repeat("1", 64),
		},
		SnapshotRef: studied.SnapshotRef{
			DatasetIdentity: "tellurion-data:bars:ashare",
			Source:          "tellurion-data:fixture:e-v44-2@2026-11-13",
		},
		UniverseRef: studied.SpecRef{ID: u.UniverseID, Version: u.Version, ContentHash: u.ContentHash},
		LabelRef:    studied.SpecRef{ID: "wfa-eval-v1", Version: studied.VersionV1, ContentHash: strings.Repeat("4", 64)},
		BaseRunSpec: studied.BaseRunSpec{
			Strategy: "momentum",
			StrategyParams: map[string]studied.Scalar{
				"lookback_days": numScalar(t, 10),
			},
			StartDate:      "2025-01-02",
			EndDate:        "2026-11-13",
			InitialCapital: 1_000_000,
			CommissionRate: 0.0003,
			SlippageRate:   0.001,
			FillTiming:     contracts.FillTimingNextOpen,
			Seed:           7,
		},
		WFAPlan:      studied.WFAPlan{TrainDays: 90, TestDays: 90, StepDays: 90, MinTrainDays: 90},
		PurgeEmbargo: run.PurgeEmbargoSpec{PurgeDays: 2, EmbargoDays: 2},
		ParameterSpace: map[string]studied.Scalar{
			"lookback_days": numScalar(t, 10),
		},
		TrialBudget:               studied.TrialBudget{MaxTrials: 3, CountingRule: studied.CountingRuleAttempts},
		PrimaryMetric:             string(studied.MetricOverallPass),
		SecondaryMetrics:          []string{"avg_test_return"},
		RiskConstraints:           "max 2% daily loss",
		CostModelRef:              "core.fees.ashare/v1",
		ExecutionAssumptions:      "next_open fills",
		RandomSeeds:               []int64{7},
		StoppingRules:             []string{"trial_budget_exhausted"},
		PassFailInconclusiveRules: "passed only when locked+valid+nonzero OOS fills+overall_pass",
		RegistrationMode:          studied.RegistrationRetrospectiveReplay,
		EvidenceEligibility:       studied.EvidenceResearchOnly,
		FrozenAt:                  "2026-12-06T15:30:00Z",
	}
	h, err := p.Hash()
	if err != nil {
		t.Fatalf("protocol Hash: %v", err)
	}
	p.ContentHash = h
	if err := p.Validate(); err != nil {
		t.Fatalf("fixture protocol: %v", err)
	}
	return &p
}

// researchStub 顶替 orchestration 与 data 两个读面，记录命中与最后一次请求。
type researchStub struct {
	hits     int32
	lastPath string
	lastAuth string
	lastBody []byte
	protocol []byte
	universe []byte
	replay   string
	status   int
	errBody  string
}

func newResearchStub(t *testing.T) (*researchStub, string) {
	t.Helper()
	u := fixtureUniverse(t)
	p := fixtureProtocol(t, u)
	rawP, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal protocol: %v", err)
	}
	rawU, err := json.Marshal(u)
	if err != nil {
		t.Fatalf("marshal universe: %v", err)
	}
	s := &researchStub{
		protocol: rawP,
		universe: rawU,
		replay:   `{"trial_id":"` + testTrialID + `","attempt":1,"parent_job_id":"wf-job-1","run_id":null}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&s.hits, 1)
		s.lastPath = r.URL.Path
		s.lastAuth = r.Header.Get("Authorization")
		if r.Body != nil {
			s.lastBody, _ = io.ReadAll(r.Body)
			r.Body.Close()
		}
		if s.status != 0 {
			w.WriteHeader(s.status)
			_, _ = w.Write([]byte(s.errBody))
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/replay"):
			_, _ = w.Write([]byte(s.replay))
		case strings.HasPrefix(r.URL.Path, "/api/research/protocols/"):
			_, _ = w.Write(s.protocol)
		case strings.HasPrefix(r.URL.Path, "/internal/research/universes/"):
			_, _ = w.Write(s.universe)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"unknown path"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return s, srv.URL
}

func withCtxToken() context.Context {
	return WithBearerTokenInContext(context.Background(), "jwt-from-inbound")
}

func TestResearchClient_GetProtocolValidatesRef(t *testing.T) {
	stub, url := newResearchStub(t)
	c := NewResearchClient(url, url, "", WithTokenFromContext())

	u := fixtureUniverse(t)
	p := fixtureProtocol(t, u)
	ref := studied.ProtocolRef{ProtocolID: p.ProtocolID, Version: p.Version, ContentHash: p.ContentHash}

	got, err := c.GetProtocol(withCtxToken(), ref)
	if err != nil {
		t.Fatalf("GetProtocol: %v", err)
	}
	if got.ProtocolID != p.ProtocolID || got.ContentHash != p.ContentHash {
		t.Errorf("协议读回不对: %+v", got)
	}
	if stub.lastAuth != "Bearer jwt-from-inbound" {
		t.Errorf("Authorization = %q，want 入站 JWT 被转发", stub.lastAuth)
	}
	if stub.lastPath != "/api/research/protocols/rp-momentum/v1" {
		t.Errorf("path = %q", stub.lastPath)
	}
}

// TestResearchClient_ProtocolHashMismatchRejected 钉住「hash 不符即拒绝」：
// ref 与已登记协议的 content_hash 不一致时，不得用「最新版本」或空串补齐。
func TestResearchClient_ProtocolHashMismatchRejected(t *testing.T) {
	_, url := newResearchStub(t)
	c := NewResearchClient(url, url, "", WithBearerToken("t"))

	u := fixtureUniverse(t)
	p := fixtureProtocol(t, u)
	bad := studied.ProtocolRef{ProtocolID: p.ProtocolID, Version: p.Version, ContentHash: strings.Repeat("9", 64)}

	_, err := c.GetProtocol(context.Background(), bad)
	if !errors.Is(err, ErrResearchHashMismatch) {
		t.Fatalf("hash 不一致必须可判定为 ErrResearchHashMismatch，got %v", err)
	}
	if !strings.Contains(err.Error(), "content_hash") {
		t.Errorf("错误必须点名 content_hash，got %v", err)
	}
}

// TestResearchClient_TamperedProtocolRejected 证明解码走契约的严格入口：
// 响应体把 canonical 内容改了一处而不换 hash ⇒ 契约 Hash 重算比对失败 ⇒ 409 语义。
func TestResearchClient_TamperedProtocolRejected(t *testing.T) {
	stub, url := newResearchStub(t)
	c := NewResearchClient(url, url, "", WithBearerToken("t"))

	u := fixtureUniverse(t)
	p := fixtureProtocol(t, u)
	// 改一个 canonical 字段（协议 ID），但不重算 content_hash。
	p.ProtocolID = "rp-momentum-tampered"
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	stub.protocol = raw

	ref := studied.ProtocolRef{ProtocolID: "rp-momentum-tampered", Version: p.Version, ContentHash: p.ContentHash}
	_, err = c.GetProtocol(context.Background(), ref)
	if !errors.Is(err, ErrResearchHashMismatch) {
		t.Fatalf("改动 canonical 内容必须被契约 hash 重算挡住，got %v", err)
	}
}

// TestResearchClient_UnknownFieldRejected：契约严格解码拒绝未登记字段。
func TestResearchClient_UnknownFieldRejected(t *testing.T) {
	stub, url := newResearchStub(t)
	c := NewResearchClient(url, url, "", WithBearerToken("t"))
	stub.protocol = []byte(`{"protocol_id":"rp-momentum","version":"v1","content_hash":"` + strings.Repeat("1", 64) + `","unexpected":1}`)

	_, err := c.GetProtocol(context.Background(), studied.ProtocolRef{
		ProtocolID: "rp-momentum", Version: "v1", ContentHash: strings.Repeat("1", 64),
	})
	if err == nil {
		t.Fatal("未知字段必须拒绝")
	}
	if !strings.Contains(err.Error(), "unknown") && !errors.Is(err, studied.ErrUnknownField) {
		t.Errorf("错误必须点名未知字段，got %v", err)
	}
}

// TestResearchClient_NoCredentialsFailsClosed：无凭证时请求根本不发出。
func TestResearchClient_NoCredentialsFailsClosed(t *testing.T) {
	stub, url := newResearchStub(t)
	c := NewResearchClient(url, url, "", WithTokenFromContext())

	ref := studied.ProtocolRef{ProtocolID: "rp-momentum", Version: "v1", ContentHash: strings.Repeat("1", 64)}
	if _, err := c.GetProtocol(context.Background(), ref); !errors.Is(err, ErrResearchNoCredentials) {
		t.Fatalf("无凭证必须 fail-closed，got %v", err)
	}
	if n := atomic.LoadInt32(&stub.hits); n != 0 {
		t.Fatalf("无凭证时不应发出请求，实际 %d 次", n)
	}
}

func TestResearchClient_ProtocolNotFound(t *testing.T) {
	stub, url := newResearchStub(t)
	stub.status = http.StatusNotFound
	stub.errBody = `{"error":"protocol not found","code":"ref_not_found"}`
	c := NewResearchClient(url, url, "", WithBearerToken("t"))

	ref := studied.ProtocolRef{ProtocolID: "rp-momentum", Version: "v1", ContentHash: strings.Repeat("1", 64)}
	_, err := c.GetProtocol(context.Background(), ref)
	if !errors.Is(err, ErrResearchNotFound) {
		t.Fatalf("404 必须映射成 ErrResearchNotFound，got %v", err)
	}
	if !strings.Contains(err.Error(), "protocol not found") {
		t.Errorf("错误必须带服务端原文，got %v", err)
	}
}

func TestResearchClient_GetUniverseValidatesRef(t *testing.T) {
	stub, url := newResearchStub(t)
	c := NewResearchClient(url, url, "", WithBearerToken("t"))

	u := fixtureUniverse(t)
	ref := studied.SpecRef{ID: u.UniverseID, Version: u.Version, ContentHash: u.ContentHash}
	got, err := c.GetUniverse(context.Background(), ref)
	if err != nil {
		t.Fatalf("GetUniverse: %v", err)
	}
	if len(got.Symbols) != 2 || got.Symbols[0] != "000001.SZ" {
		t.Errorf("symbols 不对: %v", got.Symbols)
	}
	if !strings.HasPrefix(stub.lastPath, "/internal/research/universes/") {
		t.Errorf("path = %q", stub.lastPath)
	}

	bad := ref
	bad.ContentHash = strings.Repeat("8", 64)
	if _, err := c.GetUniverse(context.Background(), bad); !errors.Is(err, ErrResearchHashMismatch) {
		t.Fatalf("universe hash 不一致必须拒绝，got %v", err)
	}
}

// TestResearchClient_SubmitReplayWireShape 钉 replay 请求体：只发幂等键，
// 键名是 snake_case（不把冻结值再发一遍，也不出现 Go 字段名键）。
func TestResearchClient_SubmitReplayWireShape(t *testing.T) {
	stub, url := newResearchStub(t)
	c := NewResearchClient(url, url, "", WithBearerToken("t"))

	u := fixtureUniverse(t)
	p := fixtureProtocol(t, u)
	ref := studied.ProtocolRef{ProtocolID: p.ProtocolID, Version: p.Version, ContentHash: p.ContentHash}

	trial, err := c.SubmitReplay(context.Background(), ref, "run-1#0")
	if err != nil {
		t.Fatalf("SubmitReplay: %v", err)
	}
	if trial.TrialID != testTrialID || trial.Attempt != 1 {
		t.Errorf("trial 回执不对: %+v", trial)
	}
	if trial.ParentJobID == nil || *trial.ParentJobID != "wf-job-1" {
		t.Errorf("parent_job_id 必须原样透出: %+v", trial)
	}
	if trial.RunID != nil {
		t.Errorf("run_id=null 时不得编造值: %+v", trial)
	}
	if stub.lastPath != "/api/research/protocols/rp-momentum/v1/replay" {
		t.Errorf("path = %q", stub.lastPath)
	}

	var body map[string]any
	if err := json.Unmarshal(stub.lastBody, &body); err != nil {
		t.Fatalf("replay 请求体不是 JSON: %v（原文 %q）", err, stub.lastBody)
	}
	if v := wireKeyViolations("replay", body, []string{"idempotency_key"}); len(v) > 0 {
		t.Errorf("replay 请求体键集合不符：%s", strings.Join(v, "；"))
	}
	if v := goFieldNameViolations("replay", body); len(v) > 0 {
		t.Errorf("replay 请求体出现 Go 字段名形状的键：%s", strings.Join(v, "；"))
	}
	if body["idempotency_key"] != "run-1#0" {
		t.Errorf("idempotency_key = %v", body["idempotency_key"])
	}
}

func TestResearchClient_SubmitReplayRejectsBadTrialID(t *testing.T) {
	for _, tt := range []struct {
		name string
		body string
	}{
		{name: "非法 hex", body: `{"trial_id":"not-hex","attempt":1}`},
		{name: "attempt 为 0", body: `{"trial_id":"` + testTrialID + `","attempt":0}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stub, url := newResearchStub(t)
			stub.replay = tt.body
			c := NewResearchClient(url, url, "", WithBearerToken("t"))
			ref := studied.ProtocolRef{ProtocolID: "rp-momentum", Version: "v1", ContentHash: strings.Repeat("1", 64)}
			if _, err := c.SubmitReplay(context.Background(), ref, "k"); err == nil {
				t.Fatal("非法回执必须拒绝")
			}
		})
	}
}

// TestResearchClient_ReplayFailureIsVisible：受理失败不得吞成「已登记」。
func TestResearchClient_ReplayFailureIsVisible(t *testing.T) {
	stub, url := newResearchStub(t)
	stub.status = http.StatusInternalServerError
	stub.errBody = `{"error":"trial_budget_exhausted: 已达上限","code":"trial_budget_exhausted"}`
	c := NewResearchClient(url, url, "", WithBearerToken("t"))

	ref := studied.ProtocolRef{ProtocolID: "rp-momentum", Version: "v1", ContentHash: strings.Repeat("1", 64)}
	_, err := c.SubmitReplay(context.Background(), ref, "k")
	if err == nil {
		t.Fatal("replay 500 必须变成 error")
	}
	if !strings.Contains(err.Error(), "trial_budget_exhausted") {
		t.Errorf("错误必须带服务端原文，got %v", err)
	}
}
