package main

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	studied "github.com/ruoxizhnya/tellurion-contracts/research"
	"github.com/ruoxizhnya/tellurion-kit/httpserver"

	"tellurion-agent/pkg/ai/research"
	"tellurion-agent/pkg/aistore"
)

// researchContextReader 是「读回已落库研究坐标」的取数面。*aistore.Store 满足它。
type researchContextReader interface {
	ListResearchContexts(ctx context.Context, runID string) ([]aistore.ExperimentResearchContext, error)
}

// ResearchContextView 是一次尝试的研究坐标消费结果（对外读面）。
//
// `state` 是三态：present / legacy_unfrozen / invalid。**没有**「空」这一态 ——
// 缺键是 legacy_unfrozen（合法且不可晋级），读不懂是 invalid（账本漂移）。
type ResearchContextView struct {
	ExperimentID int64  `json:"experiment_id"`
	Seq          int    `json:"seq"`
	Status       string `json:"status"`
	// State 见 research.ContextPresent / ContextLegacyUnfrozen / ContextInvalid。
	State string `json:"state"`
	// ResearchContext 只在 state=present 时非 nil（契约类型）。
	ResearchContext *studied.ResearchContext `json:"research_context,omitempty"`
	// Reason 只在 state=invalid 时非空，带契约原文。
	Reason string `json:"reason,omitempty"`
	// Promotable 只在 state=present 时为 true：legacy/unfrozen 与 invalid 都
	// 不具晋级资格（设计 §7.4）。
	Promotable bool `json:"promotable"`
}

// ResearchContextsResponse 是一轮已落库尝试的研究坐标读面。
type ResearchContextsResponse struct {
	RunID string `json:"run_id"`
	// Count 是读回的行数；0 表示这一轮在库里没有尝试行（不是「读失败」）。
	Count int `json:"count"`
	// Experiments 按 seq 升序。
	Experiments []ResearchContextView `json:"experiments"`
}

// ResearchContexts 读回某一轮已落库的研究坐标（V3.0 M0 · agent 侧消费）。
//
// 为什么读库而不是读内存里的 run：内存里的 run 在进程重启后就没了，而
// 「旧 run / artifact / evidence 仍可读且明确 legacy/unfrozen」是 M0 出口 #4。
// 落库的行才是历史读面的真相源。
//
// 三态判定全部委托 `research.Consume`（契约严格解码 + Validate）：
//   - 缺键 ⇒ legacy_unfrozen（不写 research_context 的旧轮次，不可晋级）；
//   - 有键但读不懂 ⇒ invalid（账本漂移，原文进 reason，**不**降级成 legacy）；
//   - 读面未装配 / 读库失败 ⇒ 503（不给一个看起来正常的空数组）。
func (h *ExploreHandler) ResearchContexts(c *gin.Context) {
	runID := c.Param("runID")
	if h.contexts == nil {
		httpserver.FailCode(c, http.StatusServiceUnavailable, "research_context_unavailable",
			"研究坐标读面未装配：拒绝用空数组冒充「这一轮没有坐标」")
		return
	}
	rows, err := h.contexts.ListResearchContexts(c.Request.Context(), runID)
	if err != nil {
		httpserver.FailCode(c, http.StatusServiceUnavailable, "research_context_unavailable",
			"读取已落库的研究坐标失败："+err.Error())
		return
	}
	out := ResearchContextsResponse{RunID: runID, Count: len(rows), Experiments: make([]ResearchContextView, 0, len(rows))}
	for _, row := range rows {
		consumed := research.Consume(row.Raw, row.Present)
		out.Experiments = append(out.Experiments, ResearchContextView{
			ExperimentID:    row.ExperimentID,
			Seq:             row.Seq,
			Status:          row.Status,
			State:           consumed.State,
			ResearchContext: consumed.Context,
			Reason:          consumed.Reason,
			Promotable:      consumed.Promotable(),
		})
	}
	c.JSON(http.StatusOK, out)
}

// WithResearchContexts 装配研究坐标读面。nil 合法 = 显式声明未装配（读面 503）。
func (h *ExploreHandler) WithResearchContexts(r researchContextReader) *ExploreHandler {
	h.contexts = r
	return h
}
