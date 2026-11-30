// AI_API_URL 必须整条原样 POST —— 客户端不替调用方拼 /chat/completions。
//
// WHY：换供应商（Ark Agent Plan / MiniMax / DeepSeek）时最易犯的错是只填基址
// （如 https://ark.cn-beijing.volces.com/api/plan/v3），以为客户端会补路径。
// doChatOnceFull 直接把它当 URL 用（http.NewRequestWithContext），这类配置会
// POST 到基址本身、由对端回 404 / InvalidEndpointOrModel，报错离根因很远。
// 这条用例把「原样使用、不拼接」钉进测试，避免有人后来加一层"智能拼接"。
package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient_Chat_PostsAPIURLVerbatim(t *testing.T) {
	const endpoint = "/api/plan/v3/chat/completions"

	var gotMethod, gotPath, gotAuth, gotModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		gotAuth = r.Header.Get("Authorization")

		var req ChatRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		gotModel = req.Model

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, chatResponseJSON("ok", nil))
	}))
	defer srv.Close()

	c := newTestClient(t, srv,
		WithAPIURL(srv.URL+endpoint),
		WithModel("deepseek-v4.1-flash"),
	)
	resp, err := c.Chat(context.Background(), []ChatMessage{{Role: "user", Content: "ping"}})
	require.NoError(t, err)
	assert.Equal(t, "ok", resp)

	assert.Equal(t, http.MethodPost, gotMethod)
	assert.Equal(t, endpoint, gotPath,
		"AI_API_URL 是否以 /chat/completions 结尾由配置方负责；客户端只做原样 POST")
	assert.Equal(t, "Bearer test-key", gotAuth)
	assert.Equal(t, "deepseek-v4.1-flash", gotModel, "AI_MODEL 原样进 body.model")
}
