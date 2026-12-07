package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	studied "github.com/ruoxizhnya/tellurion-contracts/research"
	"github.com/ruoxizhnya/tellurion-contracts/run"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai/client"
	agentresearch "tellurion-agent/pkg/ai/research"
)

func m0NumScalar(t *testing.T, v float64) studied.Scalar {
	t.Helper()
	s, err := studied.NewNumberScalar(v)
	if err != nil {
		t.Fatalf("NewNumberScalar(%v): %v", v, err)
	}
	return s
}

// m0Universe 是顶替 data 读面的合法 UniverseSpec（hash 由契约派生）。
func m0Universe(t *testing.T) *studied.UniverseSpec {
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

func m0Protocol(t *testing.T, u *studied.UniverseSpec) *studied.ResearchProtocol {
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
				"lookback_days": m0NumScalar(t, 10),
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
			"lookback_days": m0NumScalar(t, 10),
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

// m0ProtocolView / m0UniverseView 复刻 owner 读面的**真实**形状（身份 + canonical），
// 不是契约对象本身 —— 2026-12-07 实测：orchestration 给 canonical 字符串，
// data 给 canonical 对象且另带 created_at / pit_assertion 展示字段。
func m0ProtocolView(t *testing.T, p *studied.ResearchProtocol) []byte {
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

func m0UniverseView(t *testing.T, u *studied.UniverseSpec) []byte {
	t.Helper()
	encoded, err := json.Marshal(u)
	if err != nil {
		t.Fatalf("marshal universe: %v", err)
	}
	var canonical map[string]any
	if err := json.Unmarshal(encoded, &canonical); err != nil {
		t.Fatalf("decode universe: %v", err)
	}
	delete(canonical, "content_hash") // 契约规定它不参与 canonical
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

// researchBackend 顶替 orchestration（协议读 + replay 受理）与 data（universe）。
type researchBackend struct {
	hits         int32
	replayHits   int32
	replayStatus int
	replayBody   string
	protoStatus  int
	protoBody    string
	univStatus   int
	univBody     string
	protocol     []byte
	universe     []byte
}

func (b *researchBackend) trialCount() int { return int(atomic.LoadInt32(&b.replayHits)) }

func newResearchBackend(t *testing.T) (*researchBackend, *httptest.Server) {
	t.Helper()
	u := m0Universe(t)
	p := m0Protocol(t, u)
	b := &researchBackend{protocol: m0ProtocolView(t, p), universe: m0UniverseView(t, u)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&b.hits, 1)
		switch {
		case strings.HasSuffix(r.URL.Path, "/replay"):
			n := int(atomic.AddInt32(&b.replayHits, 1))
			if b.replayStatus != 0 {
				w.WriteHeader(b.replayStatus)
				_, _ = w.Write([]byte(b.replayBody))
				return
			}
			// 每次提交是新 trial：32 位十六进制、补零到 32 位。
			_, _ = w.Write([]byte(fmt.Sprintf(
				`{"trial_id":"%032x","attempt":1,"parent_job_id":"wf-job-1","run_id":null}`, n)))
		case strings.HasPrefix(r.URL.Path, "/api/research/protocols/"):
			if b.protoStatus != 0 {
				w.WriteHeader(b.protoStatus)
				_, _ = w.Write([]byte(b.protoBody))
				return
			}
			_, _ = w.Write(b.protocol)
		case strings.HasPrefix(r.URL.Path, "/internal/research/universes/"):
			if b.univStatus != 0 {
				w.WriteHeader(b.univStatus)
				_, _ = w.Write([]byte(b.univBody))
				return
			}
			_, _ = w.Write(b.universe)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"unknown path"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return b, srv
}

// newM0Router 装配一个带协议读面的探索处理器；windowBars 足够支撑冻结 lookback。
func newM0Router(t *testing.T, srvURL string, opts ...client.Option) (*gin.Engine, *ExploreHandler) {
	t.Helper()
	h := NewExploreHandler(&fakeExploreRunner{}, nil)
	h.windowBars = &fakeWindowBars{bars: 60}
	h.research = client.NewResearchClient(srvURL, srvURL, "", opts...)
	r := newExploreRouter(h)
	return r, h
}

// m0ProtocolRefHash 返回 fixture 协议的 content_hash（契约派生）。
func m0ProtocolRefHash(t *testing.T) string {
	t.Helper()
	return m0Protocol(t, m0Universe(t)).ContentHash
}

func postJSONAuth(r *gin.Engine, path, body, token string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	r.ServeHTTP(w, req)
	return w
}

func m0ProtocolBody(t *testing.T, extra string) string {
	t.Helper()
	ref := `"protocol_ref":{"protocol_id":"rp-momentum","version":"v1","content_hash":"` + m0ProtocolRefHash(t) + `"}`
	if extra == "" {
		return `{"description":"做一个动量策略",` + ref + `}`
	}
	return `{"description":"做一个动量策略",` + extra + `,` + ref + `}`
}

func startWithRef(t *testing.T, r *gin.Engine, extra string) (int, map[string]any, *httptest.ResponseRecorder) {
	t.Helper()
	w := postJSONAuth(r, "/api/explore/runs", m0ProtocolBody(t, extra), "")
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out, w
}

// TestExploreProtocolRef：提供有效 protocol_ref 时按冻结值启动，并在每次尝试
// 的 research_context 里带上协议坐标与 orchestration 受理的 trial。
func TestExploreProtocolRef(t *testing.T) {
	backend, srv := newResearchBackend(t)
	r, _ := newM0Router(t, srv.URL, client.WithBearerToken("svc"))

	code, start, w := startWithRef(t, r, `"max_tries":2`)
	require.Equal(t, http.StatusOK, code, w.Body.String())
	assert.Equal(t, "2025-01-02", start["start_date"], "日期必须取冻结值")
	assert.Equal(t, "2026-11-13", start["end_date"])
	assert.EqualValues(t, 2, start["stock_pool_size"], "票池必须取 universe 成员")
	assert.EqualValues(t, 10, start["lookback_min"], "搜索窗口必须取冻结值")
	assert.EqualValues(t, 10, start["lookback_max"])
	assert.EqualValues(t, 2, start["max_tries"])
	assert.EqualValues(t, 3, start["trial_budget"])
	assert.Equal(t, string(studied.RegistrationRetrospectiveReplay), start["registration_mode"])

	runID, _ := start["run_id"].(string)
	require.NotEmpty(t, runID)
	st := waitDone(t, r, runID)
	require.Len(t, st.Attempts, 2)
	assert.Equal(t, string(studied.RegistrationRetrospectiveReplay), st.RegistrationMode)

	seenTrials := map[string]bool{}
	for _, a := range st.Attempts {
		require.NotNil(t, a.ResearchContext, "协议轮次每次尝试都要带 research_context")
		assert.Equal(t, studied.RegistrationRetrospectiveReplay, a.ResearchContext.RegistrationMode)
		assert.Equal(t, studied.EvidenceResearchOnly, a.ResearchContext.EvidenceEligibility)
		assert.Equal(t, m0ProtocolRefHash(t), a.ResearchContext.ProtocolRef.ContentHash)
		assert.NotEmpty(t, a.ResearchContext.TrialID)
		seenTrials[a.ResearchContext.TrialID] = true
	}
	assert.Len(t, seenTrials, 2, "每次尝试是新 trial（不同幂等键）")
	assert.Equal(t, 2, backend.trialCount())
}

// TestExploreRejectsProtocolOverrides：请求里的日期 / 票池 / 窗口 / 预算
// 任何一项覆盖冻结值都必须拒绝，且**一次 replay 都不登记**。
func TestExploreRejectsProtocolOverrides(t *testing.T) {
	backend, srv := newResearchBackend(t)
	r, _ := newM0Router(t, srv.URL, client.WithBearerToken("svc"))

	cases := []struct {
		name     string
		extra    string
		wantCode int
		wantWord string
	}{
		{"日期覆盖", `"start_date":"2024-01-01"`, http.StatusBadRequest, "start_date"},
		{"结束日期覆盖", `"end_date":"2027-01-01"`, http.StatusBadRequest, "end_date"},
		{"票池覆盖", `"stock_pool":["000001.SZ"]`, http.StatusBadRequest, "stock_pool"},
		{"窗口覆盖", `"lookback_min":5`, http.StatusBadRequest, "lookback_min"},
		{"超 trial 预算", `"max_tries":5`, http.StatusConflict, "trial_budget"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := postJSONAuth(r, "/api/explore/runs", m0ProtocolBody(t, tc.extra), "")
			assert.Equal(t, tc.wantCode, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), tc.wantWord)
			assert.Equal(t, 0, backend.trialCount(), "被拒绝的请求不得登记 trial")
		})
	}
}

// TestExploreLegacyUnfrozen：没有 protocol_ref 的旧请求保持既有行为，
// 轮次读面标 legacy_unfrozen，且不写 research_context（契约没有这一态）。
func TestExploreLegacyUnfrozen(t *testing.T) {
	backend, srv := newResearchBackend(t)
	r, _ := newM0Router(t, srv.URL, client.WithBearerToken("svc"))

	runID := startRun(t, r, `{"description":"做一个动量策略","max_tries":2}`)
	st := waitDone(t, r, runID)
	require.Len(t, st.Attempts, 2)
	assert.Equal(t, agentresearch.LegacyUnfrozen, st.RegistrationMode)

	for _, a := range st.Attempts {
		assert.Nil(t, a.ResearchContext, "legacy 轮次不得携带 research_context（契约没有 legacy 一态）")
	}
	assert.Equal(t, 0, backend.trialCount(), "legacy 不登记 trial")
	assert.Equal(t, 0, int(atomic.LoadInt32(&backend.hits)), "legacy 不访问协议读面")
}

// TestTrialWritebackFailureVisible：replay 受理失败不得被吞 —— 每次尝试都
// 必须带上失败原因，run 也不得产出看起来正常的「最优」。
func TestTrialWritebackFailureVisible(t *testing.T) {
	backend, srv := newResearchBackend(t)
	backend.replayStatus = http.StatusInternalServerError
	backend.replayBody = `{"error":"trial log unavailable","code":"environment_failed"}`
	r, _ := newM0Router(t, srv.URL, client.WithBearerToken("svc"))

	code, start, w := startWithRef(t, r, `"max_tries":2`)
	require.Equal(t, http.StatusOK, code, w.Body.String())
	runID, _ := start["run_id"].(string)
	require.NotEmpty(t, runID)

	st := waitDone(t, r, runID)
	require.Len(t, st.Attempts, 2)
	for _, a := range st.Attempts {
		assert.False(t, a.OK, "trial 登记失败不得算成功")
		assert.Contains(t, a.Error, "研究 trial 登记失败")
		assert.Contains(t, a.Error, "trial log unavailable", "服务端原文必须带出来")
		assert.Nil(t, a.ResearchContext, "没有 trial 坐标时不得编一个")
	}
	assert.Nil(t, st.BestSeq, "没有成功尝试不得产出最优候选")
	assert.Equal(t, 2, backend.trialCount())
}

// TestExploreProtocolHashMismatch：ref 与已登记协议不一致 ⇒ 409，一次 trial 不登记。
func TestExploreProtocolHashMismatch(t *testing.T) {
	backend, srv := newResearchBackend(t)
	r, _ := newM0Router(t, srv.URL, client.WithBearerToken("svc"))

	body := `{"description":"做一个动量策略","protocol_ref":{
		"protocol_id":"rp-momentum","version":"v1","content_hash":"` + strings.Repeat("9", 64) + `"}}`
	w := postJSONAuth(r, "/api/explore/runs", body, "")
	assert.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "content_hash")
	assert.Equal(t, 0, backend.trialCount())
}

// TestExploreProtocolNoCredentials：无凭证必须在读协议前就拒绝（401）。
func TestExploreProtocolNoCredentials(t *testing.T) {
	backend, srv := newResearchBackend(t)
	r, _ := newM0Router(t, srv.URL, client.WithTokenFromContext())

	w := postJSONAuth(r, "/api/explore/runs", m0ProtocolBody(t, ""), "")
	assert.Equal(t, http.StatusUnauthorized, w.Code, w.Body.String())
	assert.Equal(t, 0, int(atomic.LoadInt32(&backend.hits)), "无凭证时不得发出协议请求")
}

// TestExploreProtocolUnwired：未装配协议读面时 503，legacy 不受影响。
func TestExploreProtocolUnwired(t *testing.T) {
	h := NewExploreHandler(&fakeExploreRunner{}, nil)
	h.windowBars = &fakeWindowBars{bars: 60}
	r := newExploreRouter(h)

	w := postJSONAuth(r, "/api/explore/runs", m0ProtocolBody(t, ""), "")
	assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "未装配协议化研究读面")

	// legacy 请求不带 protocol_ref —— 未装配读面也不影响。
	runID := startRun(t, r, `{"description":"做一个动量策略","max_tries":1}`)
	_ = waitDone(t, r, runID)
}

// TestExploreProtocolBaseURLUnset：读面对象装了但 base URL 是空的（部署漏配
// RESEARCH_SERVICE_URL）—— 同样是 503，绝不降级成按请求值裸跑。
func TestExploreProtocolBaseURLUnset(t *testing.T) {
	h := NewExploreHandler(&fakeExploreRunner{}, nil)
	h.windowBars = &fakeWindowBars{bars: 60}
	h.research = client.NewResearchClient("", "", "", client.WithBearerToken("svc"))
	r := newExploreRouter(h)

	w := postJSONAuth(r, "/api/explore/runs", m0ProtocolBody(t, ""), "")
	assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
}

// TestExploreOwnerStatusMapping：owner 仓的拒绝必须**原样分类**透出，不能一律
// 502 —— 调用方要能区分「补凭证 / 换角色 / 修引用 / 等依赖」。
func TestExploreOwnerStatusMapping(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		body     string
		wantCode int
	}{
		{"owner 401", http.StatusUnauthorized, `{"error":"missing bearer","code":"unauthorized"}`, http.StatusUnauthorized},
		{"owner 403", http.StatusForbidden, `{"error":"service role required","code":"forbidden"}`, http.StatusForbidden},
		{"owner 404", http.StatusNotFound, `{"error":"protocol not found","code":"ref_not_found"}`, http.StatusNotFound},
		{"owner 409 ref hash", http.StatusConflict, `{"error":"hash differs","code":"ref_hash_mismatch"}`, http.StatusConflict},
		{"owner 409 票池不完整", http.StatusConflict, `{"error":"incomplete","code":"universe_unavailable"}`, http.StatusConflict},
		{"owner 503 依赖缺失", http.StatusServiceUnavailable, `{"error":"no calendar","code":"calendar_unavailable"}`, http.StatusServiceUnavailable},
		{"owner 500", http.StatusInternalServerError, `{"error":"boom","code":"internal"}`, http.StatusBadGateway},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			backend, srv := newResearchBackend(t)
			backend.protoStatus = tc.status
			backend.protoBody = tc.body
			r, _ := newM0Router(t, srv.URL, client.WithBearerToken("svc"))

			w := postJSONAuth(r, "/api/explore/runs", m0ProtocolBody(t, ""), "")
			assert.Equal(t, tc.wantCode, w.Code, w.Body.String())
			assert.Equal(t, 0, backend.trialCount(), "读协议被拒时不得登记 trial")
		})
	}
}

// TestExploreUniverseReadFailure：协议读得回来但 universe 读面拒绝时，同样
// 必须在启动前失败并保留 owner 的分类（不得「协议在就用请求票池」）。
func TestExploreUniverseReadFailure(t *testing.T) {
	backend, srv := newResearchBackend(t)
	backend.univStatus = http.StatusConflict
	backend.univBody = `{"error":"universe not research-only","code":"universe_not_research_only"}`
	r, _ := newM0Router(t, srv.URL, client.WithBearerToken("svc"))

	w := postJSONAuth(r, "/api/explore/runs", m0ProtocolBody(t, ""), "")
	assert.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "universe not research-only")
	assert.Equal(t, 0, backend.trialCount())
}

// TestExploreTrialBudgetExhaustedByOwner：owner 在 replay 受理时判预算耗尽
// （409 trial_budget_exhausted）—— 每次尝试都必须判失败并带出服务端原文，
// 不得吞成「已登记」或产出最优候选。
func TestExploreTrialBudgetExhaustedByOwner(t *testing.T) {
	backend, srv := newResearchBackend(t)
	backend.replayStatus = http.StatusConflict
	backend.replayBody = `{"error":"trial budget exhausted: 3/3","code":"trial_budget_exhausted"}`
	r, _ := newM0Router(t, srv.URL, client.WithBearerToken("svc"))

	code, start, w := startWithRef(t, r, `"max_tries":2`)
	require.Equal(t, http.StatusOK, code, w.Body.String())
	runID, _ := start["run_id"].(string)
	require.NotEmpty(t, runID)

	st := waitDone(t, r, runID)
	require.Len(t, st.Attempts, 2)
	for _, a := range st.Attempts {
		assert.False(t, a.OK, "预算耗尽不得算成功")
		assert.Contains(t, a.Error, "研究 trial 登记失败")
		assert.Contains(t, a.Error, "trial budget exhausted", "服务端原文必须带出来")
		assert.Nil(t, a.ResearchContext, "没有 trial 坐标时不得编一个")
	}
	assert.Nil(t, st.BestSeq, "没有成功尝试不得产出最优候选")
	assert.Equal(t, 2, backend.trialCount())
}
