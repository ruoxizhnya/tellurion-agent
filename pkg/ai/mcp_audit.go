package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"tellurion-agent/pkg/ai/tools"
	"tellurion-agent/pkg/aistore"
)

// MCP 工具调用的审计闸门（V-39.P5 / E-V39-4）。
//
// 三条硬约束（对应本点的验收口径）：
//  1. **成败都记**：工具返回错误、越权拒绝、写能力未启用、超限阻断都会落一条
//     审计；「调用失败」不是跳过审计的理由，恰好相反——它是最需要留证的一类。
//  2. **审计写不进去就不算完成**：sink 返回错误时，本次调用不被当成已交付的
//     结果（fail-closed），并把两边的错误一起带出，避免「结果看起来正常、
//     审计其实是空的」。
//  3. 只落**入参摘要**：入参可能含订单/账户/长文本，审计要能追溯，不承担回放。

// ErrMCPAuditUnavailable 表示这次调用的审计行没能写下去。调用方据此把它当成
// 一次失败的调用处理（不要重试成「成功且无审计」）。
var ErrMCPAuditUnavailable = errors.New("ai: mcp 调用审计写入失败")

// ErrMCPQuotaExceeded 表示调用主体超出了限额，调用在到达工具前就被阻断。
var ErrMCPQuotaExceeded = errors.New("ai: mcp 调用超出限额")

// MCP 调用 outcome 枚举。与 aistore 的 MCPOutcome* 常量同集合；两边的漂移由
// TestMCPAudit 用 aistore.ValidMCPOutcome 断言，避免一边加值另一边的 CHECK
// 把写入打成运行期错误。
const (
	MCPOutcomeOK            = aistore.MCPOutcomeOK
	MCPOutcomeError         = aistore.MCPOutcomeError
	MCPOutcomeDenied        = aistore.MCPOutcomeDenied
	MCPOutcomeUnsupported   = aistore.MCPOutcomeUnsupported
	MCPOutcomeQuotaRejected = aistore.MCPOutcomeQuotaRejected
)

// MCPAuditSink 是审计落地端（生产为 *aistore.Store）。
type MCPAuditSink interface {
	RecordMCPToolCall(ctx context.Context, call aistore.MCPToolCall) error
}

// MCPCallMeta 是一次调用的身份坐标（who + what + 入参摘要来源）。
type MCPCallMeta struct {
	Capability string
	Tool       string
	Args       map[string]interface{}
}

// AuditGate 把「限额」与「审计」绑在同一个调用入口上。
//
// 为什么合成一个类型：限额判定与审计写入如果各写一处，最容易出的错就是
// 「被限流的那次没记审计」或「工具报错时提前 return 跳过审计」。把两者放进
// 同一个 Call，调用方没有办法只走其中一半。
type AuditGate struct {
	sink    MCPAuditSink
	limiter *Limiter
	// now 可注入，测试用它固定耗时/时刻。
	now func() time.Time
}

// NewAuditGate 装配闸门。sink 为 nil 时直接拒绝装配：没有审计面的 MCP 调用
// 不成立（宁可不启用，也不留一个「跑了但没留证」的口子）。limiter 可为 nil
// （本层不限额，外层仍可另有限流）。
func NewAuditGate(sink MCPAuditSink, limiter *Limiter) (*AuditGate, error) {
	if sink == nil {
		return nil, errors.New("ai: 装配 mcp 审计闸门必须提供 sink（无审计面不装配）")
	}
	return &AuditGate{sink: sink, limiter: limiter, now: time.Now}, nil
}

// WithClock 替换时钟（测试用）。
func (g *AuditGate) WithClock(now func() time.Time) *AuditGate {
	if now != nil {
		g.now = now
	}
	return g
}

// Call 执行一次工具调用并落审计。
//
// 顺序：先判限额（超限直接阻断，且**照样记一条** quota_rejected），再执行 fn，
// 最后无论 fn 成败都记一条审计。审计写入失败时返回 ErrMCPAuditUnavailable，
// 与 fn 的错误一起用 errors.Join 带出——两个都要让调用方看见。
func (g *AuditGate) Call(
	ctx context.Context,
	meta MCPCallMeta,
	fn func(context.Context) (interface{}, error),
) (interface{}, error) {
	start := g.now()

	if g.limiter != nil && !g.limiter.Allow() {
		quotaErr := fmt.Errorf("%w：主体 %q 调用工具 %q 被阻断", ErrMCPQuotaExceeded, meta.Capability, meta.Tool)
		if auditErr := g.Record(ctx, meta, MCPOutcomeQuotaRejected, quotaErr, g.now().Sub(start)); auditErr != nil {
			return nil, errors.Join(quotaErr, auditErr)
		}
		return nil, quotaErr
	}

	result, callErr := fn(ctx)

	outcome := MCPOutcomeOK
	if callErr != nil {
		outcome = MCPOutcomeError
		// 出网拒绝是策略拒绝，不是「工具执行失败」：outcome 记 denied，
		// 让审计读面能把「越权」与「下游报错」分开统计。
		var denial *tools.NetworkDenial
		if errors.As(callErr, &denial) {
			outcome = MCPOutcomeDenied
		}
	}
	if auditErr := g.Record(ctx, meta, outcome, callErr, g.now().Sub(start)); auditErr != nil {
		// 审计没写下去：不把结果当成已交付。callErr 若存在也一并带出。
		return nil, errors.Join(callErr, auditErr)
	}
	return result, callErr
}

// Record 写一条审计行。调用方在**不经过 Call 的拒绝路径**（越权、写能力未
// 启用）也要调它，这样「被拒绝的调用」同样留证。
func (g *AuditGate) Record(
	ctx context.Context,
	meta MCPCallMeta,
	outcome string,
	callErr error,
	duration time.Duration,
) error {
	if g == nil || g.sink == nil {
		return fmt.Errorf("%w：审计 sink 未装配", ErrMCPAuditUnavailable)
	}
	call := aistore.MCPToolCall{
		Capability: meta.Capability,
		Tool:       meta.Tool,
		ArgsDigest: DigestArgs(meta.Args),
		Outcome:    outcome,
		DurationMS: duration.Milliseconds(),
		CalledAt:   g.now().UTC(),
	}
	if callErr != nil {
		call.ErrorText = callErr.Error()
	}
	if err := g.sink.RecordMCPToolCall(ctx, call); err != nil {
		return fmt.Errorf("%w（capability=%q, tool=%q, outcome=%s）: %w",
			ErrMCPAuditUnavailable, meta.Capability, meta.Tool, outcome, err)
	}
	return nil
}

// RecordNetworkDenial 是 tools.NetworkDenialSink 的实现：运行期出网拒绝的留痕。
//
// 「谁」来自 context（MCP Server 在 CallTool 里绑定 capability），「哪个工具 /
// 想访问什么 / 何时被拒」来自 *tools.NetworkDenial。主体缺失时**不伪造**一个
// 主体名：返回 ErrMCPAuditUnavailable，让拒绝错误里带上「这次没记下来」，
// 而不是写一行 capability="unknown" 的假证据。
func (g *AuditGate) RecordNetworkDenial(ctx context.Context, denial *tools.NetworkDenial) error {
	if g == nil || g.sink == nil {
		return fmt.Errorf("%w：审计 sink 未装配", ErrMCPAuditUnavailable)
	}
	if denial == nil {
		return fmt.Errorf("%w：拒绝记录为空", ErrMCPAuditUnavailable)
	}
	capability := tools.NetworkCallerFrom(ctx)
	if capability == "" {
		return fmt.Errorf("%w：出网拒绝缺少调用主体（tool=%q, target=%q）",
			ErrMCPAuditUnavailable, denial.Tool, denial.Target)
	}
	call := aistore.MCPToolCall{
		Capability: capability,
		Tool:       denial.Tool,
		Outcome:    aistore.MCPOutcomeDenied,
		ErrorText:  denial.Error(),
		CalledAt:   denial.At,
	}
	if err := g.sink.RecordMCPToolCall(ctx, call); err != nil {
		return fmt.Errorf("%w（capability=%q, tool=%q, target=%q）: %w",
			ErrMCPAuditUnavailable, capability, denial.Tool, denial.Target, err)
	}
	return nil
}

// DigestArgs 返回入参的 SHA-256 摘要（规范化 JSON 后计算）。//
// encoding/json 对 map 的键排序，因此同一份入参得到同一个摘要。包含无法
// JSON 化的值（函数、通道等）时返回 "<unhashable>"：审计照写，但如实标明
// 摘要不可得，不伪造一个看起来正常的哈希。
func DigestArgs(args map[string]interface{}) string {
	if args == nil {
		args = map[string]interface{}{}
	}
	payload, err := json.Marshal(args)
	if err != nil {
		return "<unhashable>"
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}
