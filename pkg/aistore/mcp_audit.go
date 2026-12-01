package aistore

import (
	"context"
	"fmt"
	"time"
)

// MCP 工具调用审计（V-39.P5 / E-V39-4）。
//
// 一行 = 一次 MCP 工具调用尝试。口径：
//   - **成败都记**：调用失败、越权拒绝、写能力未启用、超限阻断都各有一行，
//     否则「失败的调用」正好是最需要留证的那一类；
//   - 只落入参摘要（args_digest），不落原始入参：入参里可能有订单、账户或
//     长文本，审计表的用途是「可追溯」而不是「可回放」；
//   - outcome 用固定枚举并用 CHECK 约束在库里，写面先在 Go 侧判一次，错误
//     能点名取值而不是把约束违例丢给调用方。

// MCPToolCall 是一次 MCP 工具调用的审计行。
type MCPToolCall struct {
	// Capability 是调用主体（能力声明的 Name）。
	Capability string
	// Tool 是被调用的工具名。
	Tool string
	// ArgsDigest 是入参的 SHA-256 摘要（规范化 JSON 后计算）。
	ArgsDigest string
	// Outcome 见下面 MCPOutcome* 常量。
	Outcome string
	// ErrorText 是失败原因原文（成功时为空）。
	ErrorText string
	// DurationMS 是调用耗时（毫秒）。
	DurationMS int64
	// CalledAt 是调用发生时刻；零值取当前 UTC 时间。
	CalledAt time.Time
}

// MCP 调用的 outcome 枚举。与 pkg/ai 的 MCPOutcome* 常量同集合（漂移由
// pkg/ai 的 TestMCPAudit 断言 ValidMCPOutcome 覆盖到）。
const (
	MCPOutcomeOK            = "ok"
	MCPOutcomeError         = "error"
	MCPOutcomeDenied        = "denied"
	MCPOutcomeUnsupported   = "unsupported"
	MCPOutcomeQuotaRejected = "quota_rejected"
)

// ValidMCPOutcome 判定 outcome 是否在枚举内。
func ValidMCPOutcome(outcome string) bool {
	switch outcome {
	case MCPOutcomeOK, MCPOutcomeError, MCPOutcomeDenied, MCPOutcomeUnsupported, MCPOutcomeQuotaRejected:
		return true
	default:
		return false
	}
}

// RecordMCPToolCall 落一条调用审计。
//
// 这是本仓唯一写 ai.mcp_tool_calls 的入口。返回错误时调用方**不得**把这次
// 调用当成已审计的成功（审计缺失等于没有留证）。
func (s *Store) RecordMCPToolCall(ctx context.Context, call MCPToolCall) error {
	if call.Capability == "" {
		return fmt.Errorf("aistore: mcp 调用审计缺少 capability")
	}
	if call.Tool == "" {
		return fmt.Errorf("aistore: mcp 调用审计缺少 tool")
	}
	if !ValidMCPOutcome(call.Outcome) {
		return fmt.Errorf("aistore: mcp 调用审计的 outcome %q 不在枚举内", call.Outcome)
	}
	calledAt := call.CalledAt
	if calledAt.IsZero() {
		calledAt = time.Now().UTC()
	}

	_, err := s.pool.Exec(ctx, `
		INSERT INTO ai.mcp_tool_calls
			(capability, tool, args_digest, outcome, error_text, duration_ms, called_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, call.Capability, call.Tool, call.ArgsDigest, call.Outcome,
		call.ErrorText, call.DurationMS, calledAt.UTC())
	if err != nil {
		return fmt.Errorf("aistore: 写入 mcp 调用审计（%s/%s, outcome=%s）: %w",
			call.Capability, call.Tool, call.Outcome, err)
	}
	return nil
}
