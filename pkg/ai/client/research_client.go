package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"tellurion-agent/pkg/ai/research"
)

// ResearchClient 是 orchestration / data 的 research 读面与 replay 受理面
// （V3.0 M0-01，设计 §7.1–§7.4）。
//
// 它沿用本包既有的鉴权模型：入站 JWT（WithTokenFromContext）优先，其次服务间
// token（WithServiceToken）。与 BacktestClient 不同的地方只有一处：
// **没有 loopback 匿名例外** —— 协议校验与 trial 登记是研究证据的坐标，
// 无凭证时直接拒绝（ErrResearchNoCredentials），不降级成匿名调用。
//
// 只在 protocol_ref 这条腿上使用；legacy/unfrozen 请求不经过这里，既有行为不变。
type ResearchClient struct {
	orchestratorURL string
	dataURL         string
	httpClient      *http.Client
	auth            authSettings
	// dataToken 是 data 读面（UniverseSpec）的服务 token。空则回落到
	// 与 orchestration 同一条凭证链 —— data 的 service 档与 orchestration 的
	// 凭证在部署里可以分开注入。
	dataToken string
}

// ErrResearchNoCredentials 是 research 调用的 fail-closed 凭证闸。
var ErrResearchNoCredentials = errors.New("research request has no bearer token (fail-closed)")

// ErrResearchNotFound 表示协议/宇宙不存在（404 / 422）—— 引用不可读，不得猜默认。
var ErrResearchNotFound = errors.New("research object not found")

// ErrResearchHashMismatch 表示 ref 与 owner 仓登记值不一致（409 ref_hash_mismatch）。
var ErrResearchHashMismatch = errors.New("research content_hash mismatch")

// ErrResearchRejected 是其余非 2xx 的兜底哨兵；错误文案带服务端原文。
var ErrResearchRejected = errors.New("research request rejected")

// NewResearchClient 构造 research 客户端。
//
// dataURL 可以为空：只有需要解析 universe 成员（protocol_ref 腿）才会用到；
// 为空时 GetUniverse 直接返回装配错误，而不是退化成「按请求票池放行」。
// dataToken 是 data 读面的服务 token（空 = 沿用与 orchestration 同一条凭证链）。
func NewResearchClient(orchestratorURL, dataURL, dataToken string, opts ...Option) *ResearchClient {
	c := &ResearchClient{
		orchestratorURL: strings.TrimRight(orchestratorURL, "/"),
		dataURL:         strings.TrimRight(dataURL, "/"),
		httpClient: &http.Client{
			// 协议读与 replay 受理都是小请求；replay 本身由 orchestration
			// 异步执行，受理不该等整轮。
			Timeout: 15 * time.Second,
		},
		dataToken: strings.TrimSpace(dataToken),
	}
	for _, opt := range opts {
		opt(&c.auth)
	}
	if c.auth.transport != nil {
		c.httpClient.Transport = c.auth.transport
	}
	return c
}

// Configured 报告 base URL 是否装配（空 = 未装配，protocol_ref 请求应 503）。
func (c *ResearchClient) Configured() bool {
	return c != nil && c.orchestratorURL != ""
}

// GetProtocol 读回冻结协议并校验 ref（id/version/content_hash 三向一致）。
func (c *ResearchClient) GetProtocol(ctx context.Context, ref research.ProtocolRef) (*research.Protocol, error) {
	if err := ref.Validate(); err != nil {
		return nil, err
	}
	if !c.Configured() {
		return nil, fmt.Errorf("orchestration research base URL 未装配：拒绝读取协议 %s/%s", ref.ProtocolID, ref.Version)
	}
	path := "/api/research/protocols/" + url.PathEscape(ref.ProtocolID) + "/" + url.PathEscape(ref.Version)
	var out research.Protocol
	if err := c.doJSON(ctx, c.orchestratorURL, "", http.MethodGet, path, nil, &out); err != nil {
		return nil, fmt.Errorf("读取协议 %s/%s 失败: %w", ref.ProtocolID, ref.Version, err)
	}
	if err := out.Validate(); err != nil {
		return nil, err
	}
	if err := out.ValidateRef(ref); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrResearchHashMismatch, err)
	}
	return &out, nil
}

// GetUniverse 从 data 读回协议引用的 UniverseSpec 成员表，并校验三元组。
func (c *ResearchClient) GetUniverse(ctx context.Context, ref research.ProtocolRef) (*research.Universe, error) {
	if err := ref.Validate(); err != nil {
		return nil, err
	}
	if c.dataURL == "" {
		return nil, fmt.Errorf("data research base URL 未装配：无法解析 universe %s/%s（拒绝按请求票池放行）",
			ref.ProtocolID, ref.Version)
	}
	path := "/internal/research/universes/" + url.PathEscape(ref.ProtocolID) + "/" + url.PathEscape(ref.Version)
	var out research.Universe
	if err := c.doJSON(ctx, c.dataURL, c.dataToken, http.MethodGet, path, nil, &out); err != nil {
		return nil, fmt.Errorf("读取 universe %s/%s 失败: %w", ref.ProtocolID, ref.Version, err)
	}
	if err := out.ValidateRef(ref); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrResearchHashMismatch, err)
	}
	return &out, nil
}

// Trial 是 replay 受理回执：trial 坐标、attempt 序号与父作业坐标（设计 §4.1 / §9.2）。
//
// `parent_job_id` / `run_id` 允许为 null：父作业在受理后才建立，run 身份可能
// 尚未产生（§4.1「run_id 可空」）。收到时原样透出，缺省时 handler 不得编造。
type Trial struct {
	TrialID     string  `json:"trial_id"`
	Attempt     int     `json:"attempt"`
	ParentJobID *string `json:"parent_job_id"`
	RunID       *string `json:"run_id"`
}

// SubmitReplay 按冻结协议登记一次 replay（每次提交 = 1 trial，设计 §5.2）。
//
// 请求体只带幂等键：冻结值由协议决定，客户端**不把请求日期/票池/参数再发一遍**，
// 避免出现「发上去的覆盖值被忽略但看起来生效了」的旧缺陷形态。
func (c *ResearchClient) SubmitReplay(ctx context.Context, ref research.ProtocolRef, idempotencyKey string) (*Trial, error) {
	if err := ref.Validate(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(idempotencyKey) == "" {
		return nil, fmt.Errorf("%w: replay 必须带幂等键", ErrResearchRejected)
	}
	if !c.Configured() {
		return nil, fmt.Errorf("orchestration research base URL 未装配：拒绝登记 trial（%s/%s）", ref.ProtocolID, ref.Version)
	}
	path := "/api/research/protocols/" + url.PathEscape(ref.ProtocolID) + "/" + url.PathEscape(ref.Version) + "/replay"
	var out Trial
	if err := c.doJSON(ctx, c.orchestratorURL, "", http.MethodPost, path,
		map[string]string{"idempotency_key": idempotencyKey}, &out); err != nil {
		return nil, fmt.Errorf("登记 trial（%s/%s）失败: %w", ref.ProtocolID, ref.Version, err)
	}
	if !isLowerHex32(out.TrialID) {
		return nil, fmt.Errorf("%w: replay 回执的 trial_id 必须是 32 位小写 hex，实际 %q", ErrResearchRejected, out.TrialID)
	}
	if out.Attempt < 1 {
		return nil, fmt.Errorf("%w: replay 回执的 attempt 必须从 1 起，实际 %d", ErrResearchRejected, out.Attempt)
	}
	return &out, nil
}

// doJSON 发一次 JSON 请求并解响应。
func (c *ResearchClient) doJSON(ctx context.Context, baseURL, explicitToken, method, path string, body any, out any) error {
	if baseURL == "" {
		return fmt.Errorf("research base URL 未装配")
	}
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("序列化请求失败: %w", err)
		}
		payload = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, baseURL+path, payload)
	if err != nil {
		return fmt.Errorf("构造 research 请求失败: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	token := c.resolveToken(ctx, explicitToken)
	if token == "" {
		return ErrResearchNoCredentials
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("research 请求失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return classifyResearchStatus(resp)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("解码 research 响应失败: %w", err)
	}
	return nil
}

// resolveToken 按「显式服务 token > 静态 token > 入站 ctx token > 服务间 token」
// 取值；空串即无凭证（调用方 fail-closed）。
func (c *ResearchClient) resolveToken(ctx context.Context, explicit string) string {
	if explicit != "" {
		return explicit
	}
	if c.auth.bearerToken != "" {
		return c.auth.bearerToken
	}
	if c.auth.tokenFromContext {
		if t := BearerTokenFromContext(ctx); t != "" {
			return t
		}
	}
	return c.auth.serviceToken
}

// classifyResearchStatus 把非 2xx 映射成哨兵 + 服务端原文。
//
// 404/422 → ref 不可读；409（或 code=ref_hash_mismatch）→ hash 不一致；
// 其余 → ErrResearchRejected，文案逐字带出来，不概括成「请求失败」。
func classifyResearchStatus(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var eb struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	_ = json.Unmarshal(raw, &eb)
	detail := strings.TrimSpace(eb.Error)
	if detail == "" {
		detail = strings.TrimSpace(string(raw))
	}
	if detail == "" {
		detail = http.StatusText(resp.StatusCode)
	}

	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnprocessableEntity:
		return fmt.Errorf("%w: %d %s", ErrResearchNotFound, resp.StatusCode, detail)
	case resp.StatusCode == http.StatusConflict || eb.Code == "ref_hash_mismatch":
		return fmt.Errorf("%w: %d %s", ErrResearchHashMismatch, resp.StatusCode, detail)
	default:
		return fmt.Errorf("%w: %d %s", ErrResearchRejected, resp.StatusCode, detail)
	}
}

func isLowerHex32(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}
