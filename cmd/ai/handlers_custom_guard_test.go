package main

// DD-09 ②：custom 缺 expression 是请求问题（400），不是服务器故障。
// 这里用「只跑规则解析」的 pipeline 注入，判定不依赖外部模型。

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai"
	"tellurion-agent/pkg/ai/intent"
	"tellurion-agent/pkg/ai/pipeline"
	yamlgen "tellurion-agent/pkg/ai/yaml"
)

func TestRunPipeline_RejectsCustomWithoutExpression(t *testing.T) {
	h := NewPipelineHandler()
	h.pipeline = pipeline.NewPipelineWithDeps(
		intent.NewParserWithClient(nil), yamlgen.NewGenerator(), &ai.MockClient{})

	w := postJSON(pipelineCountRouter(h), "/api/pipeline/run", exploreBody(t, "根据新闻情绪选股"))

	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "custom 需要 expression")
	assert.Contains(t, w.Body.String(), "expression 类")
}
