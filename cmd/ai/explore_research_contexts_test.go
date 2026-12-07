package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-agent/pkg/ai/research"
	"tellurion-agent/pkg/aistore"
)

// fakeContextReader 是研究坐标读面的替身。
type fakeContextReader struct {
	rows []aistore.ExperimentResearchContext
	err  error
}

func (f *fakeContextReader) ListResearchContexts(_ context.Context, _ string) ([]aistore.ExperimentResearchContext, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.rows, nil
}

func newResearchContextsRouter(h *ExploreHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h.RegisterExploreRoutes(r.Group("/api"))
	return r
}

const validStoredContext = `{"protocol_ref":{"protocol_id":"c2-stack-ok","version":"v1","content_hash":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},"trial_id":"0123456789abcdef0123456789abcdef","registration_mode":"retrospective_replay","evidence_eligibility":"research_only"}`

// TestResearchContexts_ThreeStates：同一轮里三种行必须各自可判 ——
// present（可晋级）/ legacy_unfrozen（缺键，不可晋级）/ invalid（读不懂，可见）。
func TestResearchContexts_ThreeStates(t *testing.T) {
	h := NewExploreHandler(nil, nil)
	h.WithResearchContexts(&fakeContextReader{rows: []aistore.ExperimentResearchContext{
		{ExperimentID: 11, Seq: 0, Status: "completed", Present: true, Raw: json.RawMessage(validStoredContext)},
		{ExperimentID: 12, Seq: 1, Status: "completed", Present: false},
		{ExperimentID: 13, Seq: 2, Status: "failed", Present: true, Raw: json.RawMessage(`{"trial_id":"short"}`)},
	}})
	r := newResearchContextsRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/explore/runs/run-1/research-contexts", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var got ResearchContextsResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, "run-1", got.RunID)
	require.Equal(t, 3, got.Count)
	require.Len(t, got.Experiments, 3)

	assert.Equal(t, research.ContextPresent, got.Experiments[0].State)
	require.NotNil(t, got.Experiments[0].ResearchContext)
	assert.Equal(t, "0123456789abcdef0123456789abcdef", got.Experiments[0].ResearchContext.TrialID)
	assert.True(t, got.Experiments[0].Promotable)

	assert.Equal(t, research.ContextLegacyUnfrozen, got.Experiments[1].State)
	assert.Nil(t, got.Experiments[1].ResearchContext, "legacy 不得凭空造坐标")
	assert.False(t, got.Experiments[1].Promotable)

	assert.Equal(t, research.ContextInvalid, got.Experiments[2].State, "读不懂的坐标不得降级成 legacy")
	assert.NotEmpty(t, got.Experiments[2].Reason)
	assert.False(t, got.Experiments[2].Promotable)
}

// TestResearchContexts_UnwiredIs503：未装配读面必须 503，不能回一个空数组
// 冒充「这一轮没有坐标」。
func TestResearchContexts_UnwiredIs503(t *testing.T) {
	h := NewExploreHandler(nil, nil)
	r := newResearchContextsRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/explore/runs/run-1/research-contexts", nil))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Contains(t, w.Body.String(), "research_context_unavailable")
}

// TestResearchContexts_ReadFailureIs503：读库失败必须 503（账本故障不能伪装成
// 「没有坐标」）。
func TestResearchContexts_ReadFailureIs503(t *testing.T) {
	h := NewExploreHandler(nil, nil)
	h.WithResearchContexts(&fakeContextReader{err: errors.New("connection refused")})
	r := newResearchContextsRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/explore/runs/run-1/research-contexts", nil))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Contains(t, w.Body.String(), "research_context_unavailable")
}

// TestResearchContexts_EmptyIsLegitimateZero：读得到但这一轮没有尝试行时，
// 200 + count=0 + 空数组是**真答案**（与 503 严格区分）。
func TestResearchContexts_EmptyIsLegitimateZero(t *testing.T) {
	h := NewExploreHandler(nil, nil)
	h.WithResearchContexts(&fakeContextReader{rows: nil})
	r := newResearchContextsRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/explore/runs/run-1/research-contexts", nil))
	require.Equal(t, http.StatusOK, w.Code)

	var got ResearchContextsResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, 0, got.Count)
	assert.Empty(t, got.Experiments)
}
