package main

// DD-09：入口拒绝必须发生在 HTTP 层（400 + 可行动文案），而不是让调用方
// 先拿到 200/202，再在异步链路里发现「这一轮其实什么都没跑」。

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func exploreBody(t *testing.T, description string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"description": description, "max_tries": 1})
	require.NoError(t, err)
	return string(b)
}

func TestExploreStart_RejectsMisdecodedDescription(t *testing.T) {
	r := newExploreRouter(NewExploreHandler(&fakeExploreRunner{}, nil))

	w := postJSON(r, "/api/explore/runs", exploreBody(t, "鍔ㄩ噺绛栫暐"))

	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "疑似非 UTF-8 编码或已被错误转码")
}

func TestRunPipeline_RejectsMisdecodedDescription(t *testing.T) {
	r := pipelineCountRouter(NewPipelineHandler())

	w := postJSON(r, "/api/pipeline/run", exploreBody(t, "鍔ㄩ噺绛栫暐"))

	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "疑似非 UTF-8 编码或已被错误转码")
}
