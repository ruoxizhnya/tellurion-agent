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

	"tellurion-agent/pkg/ai/research"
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

// ownerProtocolView 复刻 orchestration 的真实读面形状：身份 + canonical（**字符串**）。
// 2026-12-07 实测：GET /api/research/protocols/{id}/{version} 返回
// {protocol_id, version, content_hash, canonical(string), registration_mode,
// evidence_eligibility, frozen_at} —— 不是契约对象本身。
func ownerProtocolView(t *testing.T, p *studied.ResearchProtocol) []byte {
	t.Helper()
	canonical, err := p.CanonicalBytes()
	if err != nil {
		t.Fatalf("protocol CanonicalBytes: %v", err)
	}
	raw, err := json.Marshal(map[string]any{
		"protocol_id":          p.ProtocolID,
		"version":              p.Version,
		"content_hash":         p.ContentHash,
		"canonical":            string(canonical),
		"registration_mode":    string(p.RegistrationMode),
		"evidence_eligibility": string(p.EvidenceEligibility),
		"frozen_at":            p.FrozenAt,
	})
	if err != nil {
		t.Fatalf("marshal protocol view: %v", err)
	}
	return raw
}

// ownerUniverseView 复刻 data 的真实读面形状：身份 + canonical（**对象**），
// 且读面另带展示字段（created_at / pit_assertion）。
func ownerUniverseView(t *testing.T, u *studied.UniverseSpec) []byte {
	t.Helper()
	encoded, err := json.Marshal(u)
	if err != nil {
		t.Fatalf("marshal universe: %v", err)
	}
	var canonical map[string]any
	if err := json.Unmarshal(encoded, &canonical); err != nil {
		t.Fatalf("decode universe: %v", err)
	}
	// data 侧 canonical 不含 content_hash（契约规定它不参与 canonical）。
	delete(canonical, "content_hash")
	raw, err := json.Marshal(map[string]any{
		"universe_id":          u.UniverseID,
		"version":              u.Version,
		"content_hash":         u.ContentHash,
		"canonical":            canonical,
		"registration_mode":    string(u.RegistrationMode),
		"evidence_eligibility": string(u.EvidenceEligibility),
		"pit_assertion":        string(u.PITAssertion),
		"created_at":           "2026-12-07T09:00:00Z",
	})
	if err != nil {
		t.Fatalf("marshal universe view: %v", err)
	}
	return raw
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
	s := &researchStub{
		protocol: ownerProtocolView(t, p),
		universe: ownerUniverseView(t, u),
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
// 读面 canonical 的内容被改了一处而不换 hash ⇒ 契约 Hash 重算比对失败 ⇒ 409 语义。
func TestResearchClient_TamperedProtocolRejected(t *testing.T) {
	stub, url := newResearchStub(t)
	c := NewResearchClient(url, url, "", WithBearerToken("t"))

	u := fixtureUniverse(t)
	p := fixtureProtocol(t, u)
	// 改一个 canonical 字段（协议 ID），但不重算 content_hash。
	p.ProtocolID = "rp-momentum-tampered"
	stub.protocol = ownerProtocolView(t, p)

	ref := studied.ProtocolRef{ProtocolID: "rp-momentum-tampered", Version: p.Version, ContentHash: p.ContentHash}
	_, err := c.GetProtocol(context.Background(), ref)
	if !errors.Is(err, ErrResearchHashMismatch) {
		t.Fatalf("改动 canonical 内容必须被契约 hash 重算挡住，got %v", err)
	}
}

// TestResearchClient_UnknownFieldInCanonicalRejected：契约严格解码仍然作用在
// **对象**上 —— canonical 里多一个未登记字段必须拒绝（多带一个字段而 hash 照旧
// 正是最容易被静默吞掉的漂移）。
func TestResearchClient_UnknownFieldInCanonicalRejected(t *testing.T) {
	stub, url := newResearchStub(t)
	c := NewResearchClient(url, url, "", WithBearerToken("t"))

	u := fixtureUniverse(t)
	p := fixtureProtocol(t, u)
	var canonical map[string]any
	if err := json.Unmarshal(mustCanonical(t, p), &canonical); err != nil {
		t.Fatalf("decode canonical: %v", err)
	}
	canonical["unexpected"] = 1
	raw, err := json.Marshal(map[string]any{
		"protocol_id": p.ProtocolID, "version": p.Version,
		"content_hash": p.ContentHash, "canonical": canonical,
		"frozen_at": p.FrozenAt,
	})
	if err != nil {
		t.Fatalf("marshal view: %v", err)
	}
	stub.protocol = raw

	_, err = c.GetProtocol(context.Background(), studied.ProtocolRef{
		ProtocolID: p.ProtocolID, Version: p.Version, ContentHash: p.ContentHash,
	})
	if err == nil {
		t.Fatal("canonical 里的未知字段必须拒绝")
	}
	if !strings.Contains(err.Error(), "unknown") && !errors.Is(err, studied.ErrUnknownField) {
		t.Errorf("错误必须点名未知字段，got %v", err)
	}
}

// TestResearchClient_ViewExtrasTolerated：读面是 owner 的存储视图，不是契约
// 对象 —— 它多带的展示字段不得让读取失败（data 侧真实带 created_at /
// pit_assertion / registration_mode）。
func TestResearchClient_ViewExtrasTolerated(t *testing.T) {
	stub, url := newResearchStub(t)
	c := NewResearchClient(url, url, "", WithBearerToken("t"))

	u := fixtureUniverse(t)
	p := fixtureProtocol(t, u)
	var view map[string]any
	if err := json.Unmarshal(stub.protocol, &view); err != nil {
		t.Fatalf("decode view: %v", err)
	}
	view["display_note"] = "owner 自己的展示字段"
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("marshal view: %v", err)
	}
	stub.protocol = raw

	got, err := c.GetProtocol(context.Background(), studied.ProtocolRef{
		ProtocolID: p.ProtocolID, Version: p.Version, ContentHash: p.ContentHash,
	})
	if err != nil {
		t.Fatalf("读面多带展示字段不得拒绝: %v", err)
	}
	if got.ContentHash != p.ContentHash {
		t.Errorf("content_hash = %s", got.ContentHash)
	}
}

// TestResearchClient_ViewMissingPiecesRejected：读面缺 canonical / frozen_at /
// content_hash 时必须拒绝，不得按 ref 猜一个对象，也不得用当前时间伪造冻结时刻。
func TestResearchClient_ViewMissingPiecesRejected(t *testing.T) {
	u := fixtureUniverse(t)
	p := fixtureProtocol(t, u)
	ref := studied.ProtocolRef{ProtocolID: p.ProtocolID, Version: p.Version, ContentHash: p.ContentHash}

	cases := []struct {
		name   string
		mutate func(map[string]any)
		word   string
	}{
		{"缺 canonical", func(v map[string]any) { delete(v, "canonical") }, "canonical"},
		{"canonical 为 null", func(v map[string]any) { v["canonical"] = nil }, "canonical"},
		{"缺 frozen_at", func(v map[string]any) { delete(v, "frozen_at") }, "frozen_at"},
		{"缺 content_hash", func(v map[string]any) { delete(v, "content_hash") }, "content_hash"},
		{"canonical 里出现 content_hash", func(v map[string]any) {
			canonical, _ := v["canonical"].(string)
			v["canonical"] = strings.Replace(canonical, `"protocol_id"`, `"content_hash":"`+p.ContentHash+`","protocol_id"`, 1)
		}, "content_hash"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub, url := newResearchStub(t)
			c := NewResearchClient(url, url, "", WithBearerToken("t"))
			var view map[string]any
			if err := json.Unmarshal(stub.protocol, &view); err != nil {
				t.Fatalf("decode view: %v", err)
			}
			tc.mutate(view)
			raw, err := json.Marshal(view)
			if err != nil {
				t.Fatalf("marshal view: %v", err)
			}
			stub.protocol = raw

			_, err = c.GetProtocol(context.Background(), ref)
			if err == nil {
				t.Fatal("读面缺关键件必须拒绝")
			}
			if !errors.Is(err, ErrResearchRejected) {
				t.Errorf("必须可判定为 ErrResearchRejected，got %v", err)
			}
			if !strings.Contains(err.Error(), tc.word) {
				t.Errorf("错误必须点名 %s，got %v", tc.word, err)
			}
		})
	}
}

func mustCanonical(t *testing.T, p *studied.ResearchProtocol) []byte {
	t.Helper()
	canonical, err := p.CanonicalBytes()
	if err != nil {
		t.Fatalf("CanonicalBytes: %v", err)
	}
	return canonical
}

// TestResearchClient_UnconfiguredBaseURLIsUnavailable：未装配是 503 语义，
// 不是「请求被拒」（502）—— 未装配时绝不降级成按请求值裸跑。
func TestResearchClient_UnconfiguredBaseURLIsUnavailable(t *testing.T) {
	u := fixtureUniverse(t)
	p := fixtureProtocol(t, u)

	c := NewResearchClient("", "", "", WithBearerToken("t"))
	_, err := c.GetProtocol(context.Background(), studied.ProtocolRef{
		ProtocolID: p.ProtocolID, Version: p.Version, ContentHash: p.ContentHash,
	})
	if !errors.Is(err, ErrResearchUnavailable) {
		t.Fatalf("未装配 orchestration base URL 必须 ErrResearchUnavailable，got %v", err)
	}
	_, err = c.GetUniverse(context.Background(), studied.SpecRef{
		ID: u.UniverseID, Version: u.Version, ContentHash: u.ContentHash,
	})
	if !errors.Is(err, ErrResearchUnavailable) {
		t.Fatalf("未装配 data base URL 必须 ErrResearchUnavailable，got %v", err)
	}
	_, err = c.SubmitReplay(context.Background(), studied.ProtocolRef{
		ProtocolID: p.ProtocolID, Version: p.Version, ContentHash: p.ContentHash,
	}, "k")
	if !errors.Is(err, ErrResearchUnavailable) {
		t.Fatalf("未装配时 replay 也必须 ErrResearchUnavailable，got %v", err)
	}
}

// TestResearchClient_StatusClassification：owner 仓的错误码逐条映射 ——
// 409 承载四种语义，不能一律当 hash 不一致；401 / 403 / 503 各有处置。
func TestResearchClient_StatusClassification(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		body     string
		sentinel error
	}{
		{"401 无凭证", http.StatusUnauthorized, `{"error":"missing bearer","code":"unauthorized"}`, ErrResearchUnauthorized},
		{"403 角色不足", http.StatusForbidden, `{"error":"role required","code":"forbidden"}`, ErrResearchForbidden},
		{"404 引用不存在", http.StatusNotFound, `{"error":"protocol not found","code":"ref_not_found"}`, ErrResearchNotFound},
		{"409 ref hash 不符", http.StatusConflict, `{"error":"hash differs","code":"ref_hash_mismatch"}`, ErrResearchHashMismatch},
		{"409 预算耗尽", http.StatusConflict, `{"error":"budget gone","code":"trial_budget_exhausted"}`, research.ErrTrialBudgetExhausted},
		{"409 票池不完整", http.StatusConflict, `{"error":"incomplete","code":"universe_unavailable"}`, ErrResearchConflict},
		{"409 非研究档", http.StatusConflict, `{"error":"not research only","code":"universe_not_research_only"}`, ErrResearchConflict},
		{"503 日历不可用", http.StatusServiceUnavailable, `{"error":"no calendar","code":"calendar_unavailable"}`, ErrResearchUnavailable},
		{"503 walk-forward 未装配", http.StatusServiceUnavailable, `{"error":"no submitter","code":"walkforward_unavailable"}`, ErrResearchUnavailable},
		{"503 票池解析门未装配", http.StatusServiceUnavailable, `{"error":"no resolver","code":"universe_resolver_unavailable"}`, ErrResearchUnavailable},
		{"500 未知", http.StatusInternalServerError, `{"error":"boom","code":"internal"}`, ErrResearchRejected},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub, url := newResearchStub(t)
			stub.status = tc.status
			stub.errBody = tc.body
			c := NewResearchClient(url, url, "", WithBearerToken("t"))

			_, err := c.GetProtocol(context.Background(), studied.ProtocolRef{
				ProtocolID: "rp-momentum", Version: "v1", ContentHash: strings.Repeat("1", 64),
			})
			if !errors.Is(err, tc.sentinel) {
				t.Fatalf("want %v，got %v", tc.sentinel, err)
			}
		})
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
