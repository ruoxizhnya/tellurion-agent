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

	studied "github.com/ruoxizhnya/tellurion-contracts/research"

	"tellurion-agent/pkg/ai/research"
)

// ResearchClient 是 orchestration / data 的 research 读面与 replay 受理面
// （V3.0 M0-01，设计 §7.1–§7.4）。
//
// 形状一律走 `tellurion-contracts/research` 的严格解码入口
// （`ParseResearchProtocol` / `ParseUniverseSpec`）：那是「未知字段拒绝 +
// content_hash 重算比对」的唯一实现，本包不再自己解一遍。owner 读面给的是
// **身份 + canonical**（不是契约对象），本包只负责把 canonical 还原成对象、
// 补回 `content_hash` / `frozen_at` 两个派生字段（见 `assembleOwnerObject`），
// **不重算 canonical、不自己算 hash**。
//
// 鉴权沿用本包既有模型：入站 JWT（WithTokenFromContext）优先，其次服务间
// token（WithServiceToken）。与 BacktestClient 不同的只有一处：**没有 loopback
// 匿名例外** —— 协议校验与 trial 登记是研究证据的坐标，无凭证直接拒绝
// （ErrResearchNoCredentials），不降级成匿名调用。
//
// 只在 protocol_ref 这条腿上使用；legacy/unfrozen 请求不经过这里，既有行为不变。
type ResearchClient struct {
	orchestratorURL string
	dataURL         string
	httpClient      *http.Client
	auth            authSettings
	// dataToken 是 data 读面（UniverseSpec）的服务 token；空则回落到
	// 与 orchestration 同一条凭证链。
	dataToken string
}

// ErrResearchNoCredentials 是 research 调用的 fail-closed 凭证闸。
var ErrResearchNoCredentials = errors.New("research request has no bearer token (fail-closed)")

// ErrResearchNotFound 表示协议/宇宙不存在（404 / 422）—— 引用不可读，不得猜默认。
var ErrResearchNotFound = errors.New("research object not found")

// ErrResearchHashMismatch 表示 ref 与 owner 仓登记值不一致，或契约重算出
// `ErrHashMismatch`（→ 409 ref_hash_mismatch）。
var ErrResearchHashMismatch = errors.New("research content_hash mismatch")

// ErrResearchUnauthorized / ErrResearchForbidden 是 owner 仓鉴权闸的拒绝
// （401 / 403）。它们**不是**「请求被拒」这种笼统失败：调用方要么补凭证，
// 要么换角色，重试同一个请求永远不会变绿。
var (
	ErrResearchUnauthorized = errors.New("research request unauthorized")
	ErrResearchForbidden    = errors.New("research request forbidden")
)

// ErrResearchUnavailable 是「依赖不可用」（503）：本端未装配 research base URL，
// 或 owner 仓自己报依赖缺失（calendar / walk-forward / universe resolver /
// auth 未装配）。它与「请求错」严格区分 —— 未装配时**不得**降级成按请求值裸跑。
var ErrResearchUnavailable = errors.New("research dependency unavailable")

// ErrResearchConflict 是既非 hash 不符、也非预算耗尽的 409 状态冲突
// （票池成员解析不完整 / 非研究档 / 身份已登记为别的内容 / 幂等键漂移）。
var ErrResearchConflict = errors.New("research state conflict")

// ErrResearchRejected 是其余非 2xx 与解码失败的兜底哨兵；错误文案带服务端原文。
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
//
// owner 读面给的是**身份 + canonical**（`{protocol_id, version, content_hash,
// canonical, registration_mode, evidence_eligibility, frozen_at}`），不是契约
// 对象本身：`canonical` 是 owner 登记时存下的那串字节，契约的 `content_hash`
// 与 `frozen_at` 恰好**不**在 canonical 里。所以这里把 canonical 还原成对象、
// 补回这两个派生字段，再交给契约的严格入口 `ParseResearchProtocol`
// （未知字段拒绝 + content_hash 重算比对）。
//
// 关键点：**不重算 canonical、不自己算 hash** —— canonical 字节原样来自
// owner，hash 由契约从该字节重算；任何「owner 存的字节与它声明的 hash 对不上」
// 都会在契约 Validate 里失败。读面缺 canonical / 派生字段时直接拒绝，不回退
// 到「按 ref 猜一个对象」。
func (c *ResearchClient) GetProtocol(ctx context.Context, ref studied.ProtocolRef) (*studied.ResearchProtocol, error) {
	if err := ref.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", research.ErrProtocolInvalid, err)
	}
	if !c.Configured() {
		return nil, fmt.Errorf("%w: orchestration research base URL 未装配：拒绝读取协议 %s/%s",
			ErrResearchUnavailable, ref.ProtocolID, ref.Version)
	}
	path := "/api/research/protocols/" + url.PathEscape(ref.ProtocolID) + "/" + url.PathEscape(ref.Version)
	raw, err := c.doRaw(ctx, c.orchestratorURL, "", http.MethodGet, path, nil)
	if err != nil {
		return nil, fmt.Errorf("读取协议 %s/%s 失败: %w", ref.ProtocolID, ref.Version, err)
	}
	assembled, err := assembleOwnerObject(raw, "协议", true)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrResearchRejected, err)
	}
	proto, err := studied.ParseResearchProtocol(assembled)
	if err != nil {
		return nil, classifyDecodeError("协议", err)
	}
	if err := research.ValidateProtocolRef(&proto, ref); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrResearchHashMismatch, err)
	}
	return &proto, nil
}

// GetUniverse 从 data 读回协议引用的 UniverseSpec，并校验三元组。
//
// data 读面同样是**身份 + canonical**（canonical 在 data 侧是 JSON 对象）。
// 组装后交契约 `ParseUniverseSpec`（含 content_hash 重算比对）。
func (c *ResearchClient) GetUniverse(ctx context.Context, ref studied.SpecRef) (*studied.UniverseSpec, error) {
	if err := ref.Validate(); err != nil {
		return nil, fmt.Errorf("%w: universe_ref 不合法: %w", research.ErrProtocolInvalid, err)
	}
	if c.dataURL == "" {
		return nil, fmt.Errorf("%w: data research base URL 未装配：无法解析 universe %s/%s（拒绝按请求票池放行）",
			ErrResearchUnavailable, ref.ID, ref.Version)
	}
	path := "/internal/research/universes/" + url.PathEscape(ref.ID) + "/" + url.PathEscape(ref.Version)
	raw, err := c.doRaw(ctx, c.dataURL, c.dataToken, http.MethodGet, path, nil)
	if err != nil {
		return nil, fmt.Errorf("读取 universe %s/%s 失败: %w", ref.ID, ref.Version, err)
	}
	assembled, err := assembleOwnerObject(raw, "universe", false)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrResearchRejected, err)
	}
	u, err := studied.ParseUniverseSpec(assembled)
	if err != nil {
		return nil, classifyDecodeError("universe", err)
	}
	if u.UniverseID != ref.ID || u.Version != ref.Version || u.ContentHash != ref.ContentHash {
		return nil, fmt.Errorf("%w: universe_ref 指向 %s/%s@%s，读回是 %s/%s@%s",
			ErrResearchHashMismatch, ref.ID, ref.Version, ref.ContentHash, u.UniverseID, u.Version, u.ContentHash)
	}
	return &u, nil
}

// ownerView 是 owner 仓研究读面的公共形状：身份 + canonical（+ 协议侧 frozen_at）。
//
// 读面本身**不是**契约对象（它是 owner 的存储视图），所以这里不按契约严格
// 解码它 —— 严格解码作用在组装出来的对象上。读面多带展示字段（data 侧还有
// `created_at` / `registration_mode` / `pit_assertion`）不会因此被拒。
type ownerView struct {
	ContentHash string          `json:"content_hash"`
	Canonical   json.RawMessage `json:"canonical"`
	FrozenAt    string          `json:"frozen_at"`
}

// assembleOwnerObject 把 owner 读面还原成契约对象的 JSON 字节。
//
// needFrozenAt=true（协议）时 `frozen_at` 必须由读面提供 —— 契约 Validate 会
// 校验它是 RFC3339 UTC 秒级；缺了就拒绝，不填当前时间（那会把冻结时刻伪造出来）。
//
// canonical 里**出现** `content_hash` / `frozen_at` 一律视为读面漂移并拒绝：
// 契约规定这两个字段不参与 canonical，出现即说明对方存的不是契约 canonical。
func assembleOwnerObject(raw []byte, object string, needFrozenAt bool) ([]byte, error) {
	var view ownerView
	if err := json.Unmarshal(raw, &view); err != nil {
		return nil, fmt.Errorf("%s 读面不是合法 JSON: %w", object, err)
	}
	contentHash := strings.TrimSpace(view.ContentHash)
	if contentHash == "" {
		return nil, fmt.Errorf("%s 读面缺 content_hash（拒绝按 ref 猜对象）", object)
	}
	canonical, err := canonicalBytesOf(view.Canonical)
	if err != nil {
		return nil, fmt.Errorf("%s 读面缺 canonical 或形状不对: %w", object, err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(canonical, &obj); err != nil {
		return nil, fmt.Errorf("%s canonical 不是 JSON 对象: %w", object, err)
	}
	derived := []string{"content_hash"}
	values := map[string]string{"content_hash": contentHash}
	if needFrozenAt {
		frozenAt := strings.TrimSpace(view.FrozenAt)
		if frozenAt == "" {
			return nil, fmt.Errorf("%s 读面缺 frozen_at（拒绝用当前时间伪造冻结时刻）", object)
		}
		derived = append(derived, "frozen_at")
		values["frozen_at"] = frozenAt
	}
	for _, key := range derived {
		if _, dup := obj[key]; dup {
			return nil, fmt.Errorf("%s canonical 里出现了 %s（契约规定它不参与 canonical，读面已漂移）", object, key)
		}
		encoded, err := json.Marshal(values[key])
		if err != nil {
			return nil, fmt.Errorf("%s 派生字段编码失败: %w", object, err)
		}
		obj[key] = encoded
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("%s 对象组装失败: %w", object, err)
	}
	return out, nil
}

// canonicalBytesOf 取出 canonical 的字节：owner 读面里它可能是 JSON 字符串
// （orchestration：canonical 以文本存）也可能是对象（data），两种都还原成字节。
func canonicalBytesOf(raw json.RawMessage) ([]byte, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, errors.New("canonical 缺失")
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return nil, fmt.Errorf("canonical 不是合法 JSON 字符串: %w", err)
		}
		if strings.TrimSpace(s) == "" {
			return nil, errors.New("canonical 是空串")
		}
		return []byte(s), nil
	}
	if trimmed[0] != '{' {
		return nil, fmt.Errorf("canonical 既不是对象也不是字符串（首字节 %q）", trimmed[0])
	}
	return trimmed, nil
}

// Trial 是 replay 受理回执：trial 坐标、attempt 序号与父作业坐标（设计 §4.1）。
//
// `parent_job_id` / `run_id` 允许为 null：父作业在受理后才建立，run 身份可能
// 尚未产生（§4.1「run_id 可空」）。收到时原样透出，缺省时 handler 不得编造。
// 契约不持有这份回执类型（它属于 orchestration 的提交面），因此这里保留为
// agent 侧**读回执**形状，不是被复制的契约对象。
type Trial struct {
	TrialID     string  `json:"trial_id"`
	Attempt     int     `json:"attempt"`
	ParentJobID *string `json:"parent_job_id"`
	RunID       *string `json:"run_id"`
}

// SubmitReplay 按冻结协议登记一次 replay（每次提交 = 1 attempt，设计 §5.2）。
//
// 请求体只带幂等键：冻结值由协议决定，客户端**不把请求日期/票池/参数再发一遍**，
// 避免出现「发上去的覆盖值被忽略但看起来生效了」的旧缺陷形态。
func (c *ResearchClient) SubmitReplay(ctx context.Context, ref studied.ProtocolRef, idempotencyKey string) (*Trial, error) {
	if err := ref.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", research.ErrProtocolInvalid, err)
	}
	if strings.TrimSpace(idempotencyKey) == "" {
		return nil, fmt.Errorf("%w: replay 必须带幂等键", ErrResearchRejected)
	}
	if !c.Configured() {
		return nil, fmt.Errorf("%w: orchestration research base URL 未装配：拒绝登记 trial（%s/%s）",
			ErrResearchUnavailable, ref.ProtocolID, ref.Version)
	}
	path := "/api/research/protocols/" + url.PathEscape(ref.ProtocolID) + "/" + url.PathEscape(ref.Version) + "/replay"
	raw, err := c.doRaw(ctx, c.orchestratorURL, "", http.MethodPost, path,
		map[string]string{"idempotency_key": idempotencyKey})
	if err != nil {
		return nil, fmt.Errorf("登记 trial（%s/%s）失败: %w", ref.ProtocolID, ref.Version, err)
	}
	var out Trial
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("%w: replay 回执不是合法 JSON: %w", ErrResearchRejected, err)
	}
	if !isLowerHex32(out.TrialID) {
		return nil, fmt.Errorf("%w: replay 回执的 trial_id 必须是 32 位小写 hex，实际 %q", ErrResearchRejected, out.TrialID)
	}
	if out.Attempt < 1 {
		return nil, fmt.Errorf("%w: replay 回执的 attempt 必须从 1 起，实际 %d", ErrResearchRejected, out.Attempt)
	}
	return &out, nil
}

// doRaw 发一次请求并返回响应原文（解码交给契约的严格入口）。
func (c *ResearchClient) doRaw(ctx context.Context, baseURL, explicitToken, method, path string, body any) ([]byte, error) {
	if baseURL == "" {
		return nil, fmt.Errorf("research base URL 未装配")
	}
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("序列化请求失败: %w", err)
		}
		payload = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, baseURL+path, payload)
	if err != nil {
		return nil, fmt.Errorf("构造 research 请求失败: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	token := c.resolveToken(ctx, explicitToken)
	if token == "" {
		return nil, ErrResearchNoCredentials
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("research 请求失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, classifyResearchStatus(resp)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}

// resolveToken 按「显式服务 token（data 读面）> 静态 token > 入站 ctx token >
// 服务间 token」取值；空串即无凭证（调用方 fail-closed）。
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

// classifyDecodeError 把契约解码/校验错误映射成哨兵：hash 不符 → 409 语义，
// 其余（未知字段、缺字段、枚举越界）→ 拒绝（400 语义）。
func classifyDecodeError(object string, err error) error {
	if errors.Is(err, studied.ErrHashMismatch) {
		return fmt.Errorf("%w: %s content_hash 与 canonical 重算值不符: %w",
			ErrResearchHashMismatch, object, err)
	}
	return fmt.Errorf("%w: %s 未通过契约校验: %w", ErrResearchRejected, object, err)
}

// classifyResearchStatus 把非 2xx 映射成哨兵 + 服务端原文。
//
// **按 code 分流，不按状态码一刀切**：orchestration 的 409 同时承载
// `ref_hash_mismatch` / `trial_budget_exhausted` / `universe_unavailable` /
// `research_conflict` 四种语义，把它们都当「hash 不一致」会让调用方去修一个
// 根本没坏的引用。401 / 403 / 503 也各有各的处置（补凭证 / 换角色 / 等依赖），
// 不能退化成兜底的「请求被拒」。
//
// 未知 code 与 5xx 一律 ErrResearchRejected，文案逐字带出来，不概括成「请求失败」。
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
	wrap := func(sentinel error) error {
		return fmt.Errorf("%w: %d %s", sentinel, resp.StatusCode, detail)
	}

	switch eb.Code {
	case "hash_mismatch", "ref_hash_mismatch":
		return wrap(ErrResearchHashMismatch)
	case "trial_budget_exhausted":
		// 预算耗尽是协议口径的结论，不是本包自造的判断：直接复用适配层哨兵，
		// 让 HTTP 层给出 `trial_budget_exhausted` 而不是笼统的冲突。
		return wrap(research.ErrTrialBudgetExhausted)
	case "ref_not_found", "research_not_found":
		return wrap(ErrResearchNotFound)
	case "calendar_unavailable", "walkforward_unavailable", "universe_resolver_unavailable",
		"window_lock_unavailable", "kernel_filter_unavailable", "auth_unavailable",
		"dependency_unavailable":
		return wrap(ErrResearchUnavailable)
	case "universe_unavailable", "universe_not_research_only", "research_conflict",
		"legacy_unfrozen", "idempotency_conflict":
		return wrap(ErrResearchConflict)
	}

	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return wrap(ErrResearchUnauthorized)
	case http.StatusForbidden:
		return wrap(ErrResearchForbidden)
	case http.StatusNotFound, http.StatusUnprocessableEntity:
		return wrap(ErrResearchNotFound)
	case http.StatusServiceUnavailable:
		return wrap(ErrResearchUnavailable)
	case http.StatusConflict:
		return wrap(ErrResearchConflict)
	default:
		return wrap(ErrResearchRejected)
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
