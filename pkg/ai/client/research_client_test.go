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

	"tellurion-agent/pkg/ai/research"
)

const (
	testProtocolHash = "1111111111111111111111111111111111111111111111111111111111111111"
	testUniverseHash = "2222222222222222222222222222222222222222222222222222222222222222"
	testTrialID      = "33333333333333333333333333333333"
)

func protocolRef() research.ProtocolRef {
	return research.ProtocolRef{ProtocolID: "rp-momentum", Version: "v1", ContentHash: testProtocolHash}
}

const protocolJSON = `{
	"protocol_id":"rp-momentum","version":"v1",
	"content_hash":"` + testProtocolHash + `",
	"registration_mode":"retrospective_replay",
	"evidence_eligibility":"research_only",
	"universe_ref":{"protocol_id":"u-csi300-50","version":"v1","content_hash":"` + testUniverseHash + `"},
	"base_run_spec":{"strategy":"momentum","strategy_params":{"lookback_days":10,"top_n":5},
		"start_date":"2025-01-02","end_date":"2026-11-13",
		"initial_capital":1000000,"commission_rate":0.0003,"slippage_rate":0.001,
		"fill_timing":"next_open","seed":42},
	"wfa_plan":{"train_days":90,"test_days":90,"step_days":90,"min_train_days":30},
	"purge_embargo":{"purge_days":2,"embargo_days":2},
	"parameter_space":{"lookback_days":10},
	"trial_budget":{"max_trials":3,"counting_rule":"attempts"}
}`

const universeJSON = `{
	"universe_id":"u-csi300-50","version":"v1",
	"content_hash":"` + testUniverseHash + `",
	"symbols":["000001.SZ","600000.SH"]
}`

// researchStub 同时顶替 orchestration 与 data 两个读面，记录命中与最后一次请求。
type researchStub struct {
	hits      int32
	lastPath  string
	lastAuth  string
	lastBody  []byte
	protocol  string
	universe  string
	replay    string
	status    int
	errorBody string
}

func newResearchStub(t *testing.T) (*researchStub, string) {
	t.Helper()
	s := &researchStub{
		protocol: protocolJSON,
		universe: universeJSON,
		replay:   `{"trial_id":"` + testTrialID + `","attempt":1}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&s.hits, 1)
		s.lastPath = r.URL.Path
		s.lastAuth = r.Header.Get("Authorization")
		s.lastBody, _ = readAll(r)
		if s.status != 0 {
			w.WriteHeader(s.status)
			w.Write([]byte(s.errorBody))
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/replay"):
			w.Write([]byte(s.replay))
		case strings.HasPrefix(r.URL.Path, "/api/research/protocols/"):
			w.Write([]byte(s.protocol))
		case strings.HasPrefix(r.URL.Path, "/internal/research/universes/"):
			w.Write([]byte(s.universe))
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":"unknown path"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return s, srv.URL
}

func readAll(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	defer r.Body.Close()
	return io.ReadAll(r.Body)
}

func withCtxToken() context.Context {
	return WithBearerTokenInContext(context.Background(), "jwt-from-inbound")
}

func TestResearchClient_GetProtocolValidatesRef(t *testing.T) {
	stub, url := newResearchStub(t)
	c := NewResearchClient(url, url, "", WithTokenFromContext())

	got, err := c.GetProtocol(withCtxToken(), protocolRef())
	if err != nil {
		t.Fatalf("GetProtocol: %v", err)
	}
	if got.ProtocolID != "rp-momentum" || got.ContentHash != testProtocolHash {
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

	bad := protocolRef()
	bad.ContentHash = strings.Repeat("9", 64)
	_, err := c.GetProtocol(context.Background(), bad)
	if !errors.Is(err, ErrResearchHashMismatch) {
		t.Fatalf("hash 不一致必须可判定为 ErrResearchHashMismatch，got %v", err)
	}
	if !strings.Contains(err.Error(), "content_hash") {
		t.Errorf("错误必须点名 content_hash，got %v", err)
	}
}

// TestResearchClient_NoCredentialsFailsClosed：无凭证时请求根本不发出。
func TestResearchClient_NoCredentialsFailsClosed(t *testing.T) {
	stub, url := newResearchStub(t)
	c := NewResearchClient(url, url, "", WithTokenFromContext())

	if _, err := c.GetProtocol(context.Background(), protocolRef()); !errors.Is(err, ErrResearchNoCredentials) {
		t.Fatalf("无凭证必须 fail-closed，got %v", err)
	}
	if n := atomic.LoadInt32(&stub.hits); n != 0 {
		t.Fatalf("无凭证时不应发出请求，实际 %d 次", n)
	}
}

func TestResearchClient_ProtocolNotFound(t *testing.T) {
	stub, url := newResearchStub(t)
	stub.status = http.StatusNotFound
	stub.errorBody = `{"error":"protocol not found","code":"ref_not_found"}`
	c := NewResearchClient(url, url, "", WithBearerToken("t"))

	_, err := c.GetProtocol(context.Background(), protocolRef())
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

	ref := research.ProtocolRef{ProtocolID: "u-csi300-50", Version: "v1", ContentHash: testUniverseHash}
	u, err := c.GetUniverse(context.Background(), ref)
	if err != nil {
		t.Fatalf("GetUniverse: %v", err)
	}
	if len(u.Symbols) != 2 || u.Symbols[0] != "000001.SZ" {
		t.Errorf("symbols 不对: %v", u.Symbols)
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

	trial, err := c.SubmitReplay(context.Background(), protocolRef(), "run-1#0")
	if err != nil {
		t.Fatalf("SubmitReplay: %v", err)
	}
	if trial.TrialID != testTrialID || trial.Attempt != 1 {
		t.Errorf("trial 回执不对: %+v", trial)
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
			if _, err := c.SubmitReplay(context.Background(), protocolRef(), "k"); err == nil {
				t.Fatal("非法回执必须拒绝")
			}
		})
	}
}

// TestResearchClient_ReplayFailureIsVisible：受理失败不得吞成「已登记」。
func TestResearchClient_ReplayFailureIsVisible(t *testing.T) {
	stub, url := newResearchStub(t)
	stub.status = http.StatusInternalServerError
	stub.errorBody = `{"error":"trial_budget_exhausted: 已达上限","code":"trial_budget_exhausted"}`
	c := NewResearchClient(url, url, "", WithBearerToken("t"))

	_, err := c.SubmitReplay(context.Background(), protocolRef(), "k")
	if err == nil {
		t.Fatal("replay 500 必须变成 error")
	}
	if !strings.Contains(err.Error(), "trial_budget_exhausted") {
		t.Errorf("错误必须带服务端原文，got %v", err)
	}
}
