package mcp

import (
	"context"
	"errors"
	"fmt"

	"tellurion-agent/pkg/ai"
	"tellurion-agent/pkg/ai/tools"
)

// 只读 MCP Server 的首个切片（V-39.P1 / E-V39-1）。
//
// 协议栈尚未选型（ADR-049 重裁），所以这一层**不定传输与帧格式**，只定三件
// 不会随协议变的事：
//   - 暴露面：只读工具才对外列出来（写工具即使注册了也不出现）；
//   - 拒绝语义：写/管理类工具一律返回「未启用」错误，**不降级成只读执行**；
//     越权工具返回 capability 拒绝，两者可区分；
//   - 留证：每次尝试（含被拒绝的那些）都过审计闸门，见 pkg/ai.AuditGate。
//
// 写 Server 不启用的理由写在设计里：协议栈与写路径的鉴权/幂等都没定，先开
// 写面等于把「谁能改基因池」这件事留给协议层临时决定。等 I-V39.P1 的前置
// （V-40.P1/P2 的 Skill 契约与锁定参数）落地后再单独启用。

// ErrWriteUnsupported 表示被调用的工具不在只读 Server 的能力面内（写/管理类），
// 与 ErrCapabilityDenied（主体无权调用某个只读工具）是两类拒绝。
var ErrWriteUnsupported = errors.New("mcp: write capability not enabled")

// UnsupportedError 是一次「能力未启用」的结构化拒绝记录。
type UnsupportedError struct {
	Capability string           `json:"capability"`
	Tool       string           `json:"tool"`
	SideEffect tools.SideEffect `json:"-"`
}

func (e *UnsupportedError) Error() string {
	return fmt.Sprintf(
		"mcp: 工具 %q 的副作用等级是 %s，只读 Server 未启用写能力，已拒绝（不降级为只读执行）",
		e.Tool, e.SideEffect)
}

// Unwrap 让调用方用 errors.Is(err, ErrWriteUnsupported) 分类。
func (e *UnsupportedError) Unwrap() error { return ErrWriteUnsupported }

// Declaration 是 Server 对外声明的能力面。声明与运行时必须一致：声明
// Write=false 的工具调用一定被拒（E-V39-1 的一条断言）。
type Declaration struct {
	Read  bool
	Write bool
}

// Server 是只读 MCP Server。
//
// 并发安全：持有 *tools.Registry（自身并发安全）、按主体的 *ai.AuditGate
// （限额器并发安全）、只读 map；无其它可变状态。
type Server struct {
	reg    *tools.Registry
	audit  *ai.AuditGate
	byName map[string]*binding
}

// binding 是一个主体的能力声明 + 该主体的审计闸门（含限额器）。
type binding struct {
	cap  Capability
	gate *ai.AuditGate
}

// NewReadOnlyServer 装配只读 Server。
//
// sink 必填：没有审计面的 MCP 服务不装配——「跑了但没留证」是比不可用更糟的
// 状态。capabilities 为空合法（此时任何调用都会被判「未知主体」，同样是拒绝）。
//
// 返回错误的情形都是装配错误，不是运行期拒绝：reg 为 nil、sink 为 nil、
// 能力名为空或重复。这些错误在启动期暴露，不留到第一次调用。
func NewReadOnlyServer(reg *tools.Registry, capabilities []Capability, sink ai.MCPAuditSink) (*Server, error) {
	if reg == nil {
		return nil, errors.New("mcp: 装配只读 Server 需要 tools.Registry")
	}
	if sink == nil {
		return nil, errors.New("mcp: 装配只读 Server 需要审计 sink（无审计面不装配）")
	}
	// 拒绝路径也留证，因此除每主体闸门外，还需要一个不限额的闸门。
	audit, err := ai.NewAuditGate(sink, nil)
	if err != nil {
		return nil, err
	}

	byName := make(map[string]*binding, len(capabilities))
	for _, cap := range capabilities {
		if cap.Name == "" {
			return nil, errors.New("mcp: capability 的 Name 不能为空（它是审计里的主体坐标）")
		}
		if _, dup := byName[cap.Name]; dup {
			return nil, fmt.Errorf("mcp: capability %q 重复登记", cap.Name)
		}
		var limiter *ai.Limiter
		if cap.MaxCallsPerMin > 0 {
			// burst 取同一数值：允许短时打满一分钟的配额，但不允许超过。
			limiter = ai.NewLimiterWithRate(float64(cap.MaxCallsPerMin), cap.MaxCallsPerMin)
		}
		gate, err := ai.NewAuditGate(sink, limiter)
		if err != nil {
			return nil, err
		}
		byName[cap.Name] = &binding{cap: cap, gate: gate}
	}

	return &Server{reg: reg, audit: audit, byName: byName}, nil
}

// Declaration 返回本 Server 声明的能力面。只读 Server 恒为 Read=true /
// Write=false；写调用由 CallTool 拒绝，两者一致。
func (s *Server) Declaration() Declaration {
	return Declaration{Read: true, Write: false}
}

// ListTools 返回该主体在此 Server 上**可用**的工具清单。
//
// 过滤两遍：先按副作用（只留 SideEffectRead），再按主体白名单。写工具即便被
// 写进 capability.Tools 也不会出现——白名单不能把写能力「解锁」出来。
func (s *Server) ListTools(capability string) ([]tools.ToolInfo, error) {
	b, err := s.binding(capability)
	if err != nil {
		return nil, err
	}
	all := s.reg.List()
	out := make([]tools.ToolInfo, 0, len(all))
	for _, info := range all {
		if tools.Classify(info.Name) != tools.SideEffectRead {
			continue
		}
		if err := b.cap.CheckTool(info.Name); err != nil {
			continue
		}
		out = append(out, info)
	}
	return out, nil
}

// CallTool 调用一个只读工具。
//
// 判定顺序（每一步的拒绝都留审计）：
//  1. 主体是否存在（未知主体 ⇒ capability 拒绝）；
//  2. 工具是否在注册表里（未知工具 ⇒ 调用失败，不是策略拒绝）；
//  3. 副作用等级（非只读 ⇒ 能力未启用，拒绝且不执行，**不降级**）；
//  4. 主体白名单（不在 ⇒ capability 拒绝）；
//  5. 入参的路径 / 数据域（越权 ⇒ capability 拒绝）；
//  6. 限额 + 执行 + 审计（pkg/ai.AuditGate.Call）。
//
// 第 6 步之后，schema 校验（V-39.P2）发生在 Registry.Execute 内部：非法入参
// 会以 ErrInvalidArgs 返回，并被记为 outcome=error 的审计行。
func (s *Server) CallTool(
	ctx context.Context,
	capability string,
	tool string,
	args map[string]interface{},
) (interface{}, error) {
	meta := ai.MCPCallMeta{Capability: capability, Tool: tool, Args: args}

	// 出网拒绝留痕要回答「谁」：capability 是主体坐标，绑定进 context 供
	// tools.NetworkGuard 在运行期落审计行（工具名与目标闸门自己知道）。
	ctx = tools.WithNetworkCaller(ctx, capability)

	b, err := s.binding(capability)
	if err != nil {
		return nil, s.reject(ctx, meta, ai.MCPOutcomeDenied, err)
	}

	if _, err := s.reg.Get(tool); err != nil {
		return nil, s.reject(ctx, meta, ai.MCPOutcomeError, err)
	}

	if sideEffect := tools.Classify(tool); sideEffect != tools.SideEffectRead {
		unsupported := &UnsupportedError{Capability: capability, Tool: tool, SideEffect: sideEffect}
		return nil, s.reject(ctx, meta, ai.MCPOutcomeUnsupported, unsupported)
	}

	if err := b.cap.CheckTool(tool); err != nil {
		return nil, s.reject(ctx, meta, ai.MCPOutcomeDenied, err)
	}
	if err := b.cap.CheckArgs(args); err != nil {
		return nil, s.reject(ctx, meta, ai.MCPOutcomeDenied, err)
	}

	return b.gate.Call(ctx, meta, func(ctx context.Context) (interface{}, error) {
		return s.reg.Execute(ctx, tool, args)
	})
}

// binding 取主体绑定；未知主体返回 *Denial（ErrCapabilityDenied）。
func (s *Server) binding(capability string) (*binding, error) {
	b, ok := s.byName[capability]
	if !ok {
		return nil, &Denial{Capability: capability, Kind: "capability"}
	}
	return b, nil
}

// reject 记录一次拒绝并返回原因。
//
// 审计写不进去时把两个错误一起带出（errors.Join）：拒绝是既成事实，但不该
// 因为审计故障而变成「看起来没发生过」。
func (s *Server) reject(ctx context.Context, meta ai.MCPCallMeta, outcome string, cause error) error {
	if auditErr := s.audit.Record(ctx, meta, outcome, cause, 0); auditErr != nil {
		return errors.Join(cause, auditErr)
	}
	return cause
}
