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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai/client"
	"tellurion-agent/pkg/ai/research"
)

const (
	m0ProtocolHash = "1111111111111111111111111111111111111111111111111111111111111111"
	m0UniverseHash = "2222222222222222222222222222222222222222222222222222222222222222"
)

const m0ProtocolBody = `{
	"protocol_id":"rp-momentum","version":"v1",
	"content_hash":"` + m0ProtocolHash + `",
	"registration_mode":"retrospective_replay",
	"evidence_eligibility":"research_only",
	"universe_ref":{"protocol_id":"u-csi300-50","version":"v1","content_hash":"` + m0UniverseHash + `"},
	"base_run_spec":{"strategy":"momentum","strategy_params":{"lookback_days":10,"top_n":5},
		"start_date":"2025-01-02","end_date":"2026-11-13",
		"initial_capital":1000000,"commission_rate":0.0003,"slippage_rate":0.001,
		"fill_timing":"next_open","seed":42},
	"wfa_plan":{"train_days":90,"test_days":90,"step_days":90,"min_train_days":30},
	"purge_embargo":{"purge_days":2,"embargo_days":2},
	"parameter_space":{"lookback_days":10},
	"trial_budget":{"max_trials":3,"counting_rule":"attempts"}
}`

const m0UniverseBody = `{
	"universe_id":"u-csi300-50","version":"v1","content_hash":"` + m0UniverseHash + `",
	"symbols":["000001.SZ","600000.SH"]
}`

// researchBackend 顶替 orchestration（协议读 + replay 受理）与 data（universe）。
type researchBackend struct {
	hits         int32
	replayHits   int32
	replayStatus int
	// replayBody 非空时原样返回；空则按序号生成合法 trial_id（每次提交是新 trial，
	// 与真实 orchestration 的「不同 trial 不同 id」一致）。
	replayBody string
}

func (b *researchBackend) trialCount() int { return int(atomic.LoadInt32(&b.replayHits)) }

func newResearchBackend(t *testing.T) (*researchBackend, *httptest.Server) {
	t.Helper()
	b := &researchBackend{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&b.hits, 1)
		switch {
		case strings.HasSuffix(r.URL.Path, "/replay"):
			n := int(atomic.AddInt32(&b.replayHits, 1))
			if b.replayStatus != 0 {
				w.WriteHeader(b.replayStatus)
				_, _ = w.Write([]byte(`{"error":"trial log unavailable","code":"environment_failed"}`))
				return
			}
			var body string
			if b.replayBody != "" {
				body = b.replayBody
			} else {
				body = fmt.Sprintf(`{"trial_id":"%032d","attempt":1,"parent_job_id":"wf-job-1","run_id":null}`, n)
			}
			_, _ = w.Write([]byte(body))
		case strings.HasPrefix(r.URL.Path, "/api/research/protocols/"):
			_, _ = w.Write([]byte(m0ProtocolBody))
		case strings.HasPrefix(r.URL.Path, "/internal/research/universes/"):
			_, _ = w.Write([]byte(m0UniverseBody))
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

func protocolBody(extra string) string {
	if extra == "" {
		return `{"description":"做一个动量策略","protocol_ref":{"protocol_id":"rp-momentum","version":"v1","content_hash":"` + m0ProtocolHash + `"}}`
	}
	return `{"description":"做一个动量策略",` + extra + `,"protocol_ref":{"protocol_id":"rp-momentum","version":"v1","content_hash":"` + m0ProtocolHash + `"}}`
}

func startWithRef(t *testing.T, r *gin.Engine, extra string) (int, map[string]any, *httptest.ResponseRecorder) {
	t.Helper()
	w := postJSONAuth(r, "/api/explore/runs", protocolBody(extra), "")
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
	assert.Equal(t, research.RegistrationRetrospectiveReplay, start["registration_mode"])

	runID, _ := start["run_id"].(string)
	require.NotEmpty(t, runID)
	st := waitDone(t, r, runID)
	require.Len(t, st.Attempts, 2)

	seenTrials := map[string]bool{}
	for _, a := range st.Attempts {
		require.NotNil(t, a.ResearchContext, "每次尝试都要带 research_context")
		assert.Equal(t, research.RegistrationRetrospectiveReplay, a.ResearchContext.RegistrationMode)
		assert.Equal(t, research.EligibilityResearchOnly, a.ResearchContext.EvidenceEligibility)
		require.NotNil(t, a.ResearchContext.ProtocolRef)
		assert.Equal(t, m0ProtocolHash, a.ResearchContext.ProtocolRef.ContentHash)
		require.NotNil(t, a.ResearchContext.TrialID, "frozen 坐标必须带 trial_id（不得省略成 null）")
		seenTrials[*a.ResearchContext.TrialID] = true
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
			w := postJSONAuth(r, "/api/explore/runs", protocolBody(tc.extra), "")
			assert.Equal(t, tc.wantCode, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), tc.wantWord)
			assert.Equal(t, 0, backend.trialCount(), "被拒绝的请求不得登记 trial")
		})
	}
}

// TestExploreLegacyUnfrozen：没有 protocol_ref 的旧请求保持既有行为，
// 但每次尝试都标 legacy_unfrozen —— 不得写成 frozen / retrospective。
func TestExploreLegacyUnfrozen(t *testing.T) {
	backend, srv := newResearchBackend(t)
	r, _ := newM0Router(t, srv.URL, client.WithBearerToken("svc"))

	runID := startRun(t, r, `{"description":"做一个动量策略","max_tries":2}`)
	st := waitDone(t, r, runID)
	require.Len(t, st.Attempts, 2)

	for _, a := range st.Attempts {
		require.NotNil(t, a.ResearchContext, "legacy 轮次也必须留下研究坐标")
		assert.Equal(t, research.RegistrationLegacyUnfrozen, a.ResearchContext.RegistrationMode)
		assert.Equal(t, research.EligibilityResearchOnly, a.ResearchContext.EvidenceEligibility)
		assert.Nil(t, a.ResearchContext.ProtocolRef, "legacy 不得携带协议 ref")
		assert.Nil(t, a.ResearchContext.TrialID, "legacy 不得携带 trial_id")
	}
	assert.Equal(t, 0, backend.trialCount(), "legacy 不登记 trial")
	assert.Equal(t, 0, int(atomic.LoadInt32(&backend.hits)), "legacy 不访问协议读面")
}

// TestTrialWritebackFailureVisible：replay 受理失败不得被吞 —— 每次尝试都
// 必须带上失败原因，run 也不得产出看起来正常的「最优」。
func TestTrialWritebackFailureVisible(t *testing.T) {
	backend, srv := newResearchBackend(t)
	backend.replayStatus = http.StatusInternalServerError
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

	w := postJSONAuth(r, "/api/explore/runs", protocolBody(""), "")
	assert.Equal(t, http.StatusUnauthorized, w.Code, w.Body.String())
	assert.Equal(t, 0, int(atomic.LoadInt32(&backend.hits)), "无凭证时不得发出协议请求")
}

// TestExploreProtocolUnwired：未装配协议读面时 503，legacy 不受影响。
func TestExploreProtocolUnwired(t *testing.T) {
	h := NewExploreHandler(&fakeExploreRunner{}, nil)
	h.windowBars = &fakeWindowBars{bars: 60}
	r := newExploreRouter(h)

	w := postJSONAuth(r, "/api/explore/runs", protocolBody(""), "")
	assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "未装配协议化研究读面")

	// legacy 请求不带 protocol_ref —— 未装配读面也不影响。
	runID := startRun(t, r, `{"description":"做一个动量策略","max_tries":1}`)
	_ = waitDone(t, r, runID)
}
