package tools

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// 出网闸门（V-39.P3/P6；口径见 docs/adr/0004-MCP工具出网声明式.md）。
//
// 它坐在**真实连接**前面：工具挂在闸门上的 http.Client 每发一次请求，
// RoundTrip 就按 Registry.Execute 绑进来的许可判一次。三道拒绝：
//   - 没有许可（请求不在工具执行上下文里，或工具绕过了 Registry）；
//   - 工具没有声明任何出网目标（undeclared）；
//   - 目标不在声明内（out_of_scope / invalid_target）。
//
// 拒绝立即写审计（sink 必填与否见下）：留痕不依赖工具是否把错误传出来——
// 工具把错误吞掉、返回一个「空数据」的成功结果时，拒绝仍然有一行记录。

// ErrNetworkAuditUnavailable 表示这次出网拒绝没能留痕。
//
// 出现它**不会**把拒绝变成放行（拒绝是既成事实），但调用方必须看得见
// 「这次拒绝没记下来」，不能当作已审计。
var ErrNetworkAuditUnavailable = errors.New("tools: 出网拒绝未能留痕")

// NetworkGuard 是出网闸门（http.RoundTripper）。
//
// 并发安全：RoundTrip 只读自身字段；声明来自每次请求 context 里的许可，
// 不做可变缓存。
type NetworkGuard struct {
	base http.RoundTripper
	sink NetworkDenialSink
	now  func() time.Time
}

// NewNetworkGuard 装配闸门。base 为 nil 时用 http.DefaultTransport。
//
// sink 为 nil 合法但**不推荐**：拒绝仍会发生，只是这次拒绝会以
// ErrNetworkAuditUnavailable 一起返回（「拒了但没记」是显式失败，不是静默）。
func NewNetworkGuard(base http.RoundTripper, sink NetworkDenialSink) *NetworkGuard {
	if base == nil {
		base = http.DefaultTransport
	}
	return &NetworkGuard{base: base, sink: sink, now: time.Now}
}

// WithClock 替换时钟（测试用）。
func (g *NetworkGuard) WithClock(now func() time.Time) *NetworkGuard {
	if now != nil {
		g.now = now
	}
	return g
}

// HTTPClient 用本闸门做 transport 造一个 client。
//
// 工具只有挂在这个 client 上的请求才受闸门约束；「客户端自己 new 一个
// http.Client」是绕过路径，由装配侧保证（见 cmd/ai/builders.go）。
func (g *NetworkGuard) HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: g}
}

// RoundTrip 实现 http.RoundTripper。
func (g *NetworkGuard) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	permit, ok := networkPermitFrom(ctx)
	if !ok {
		return nil, g.deny(ctx, &NetworkDenial{
			Target: TargetFromURL(req.URL).String(),
			Kind:   NetworkDenialNoPermit,
			At:     g.now().UTC(),
		})
	}
	target := TargetFromURL(req.URL)
	if denial := checkTarget(permit, target); denial != nil {
		denial.At = g.now().UTC()
		return nil, g.deny(ctx, denial)
	}
	return g.base.RoundTrip(req)
}

// deny 留痕并返回拒绝错误。
//
// 顺序固定：先落审计，再返回错误；审计失败与拒绝一起带出（errors.Join），
// 两个都必须让调用方看得见。拒绝错误始终 Unwrap 到 ErrNetworkDenied。
func (g *NetworkGuard) deny(ctx context.Context, denial *NetworkDenial) error {
	if denial.At.IsZero() {
		denial.At = g.now().UTC()
	}
	if g.sink == nil {
		return errors.Join(denial, fmt.Errorf(
			"%w：未装配审计 sink（tool=%q, target=%q）", ErrNetworkAuditUnavailable, denial.Tool, denial.Target))
	}
	if err := g.sink.RecordNetworkDenial(ctx, denial); err != nil {
		return errors.Join(denial, fmt.Errorf("%w：%v", ErrNetworkAuditUnavailable, err))
	}
	return denial
}
