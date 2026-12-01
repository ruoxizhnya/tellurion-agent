package tools

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// 出网声明（V-39.P3/P6 的 agent 侧落地；口径与取舍见
// docs/adr/0004-MCP工具出网声明式.md）。
//
// 三条硬约束：
//  1. **声明在工具侧**：工具显式列出它要访问的目标（协议 + 主机 + 端口）。
//     没实现 NetworkDeclarer 的工具不是「不受限」，而是「什么都没声明」，
//     一律拒绝——不存在「没声明就等于不限」的语义。
//  2. **默认拒绝**：运行期每一次真实连接都要看 permit；没有 permit、permit
//     未声明、目标不在声明内，三种情况都是拒绝，没有放行兜底。
//  3. **拒绝必留痕**：拒绝返回 *NetworkDenial（含工具、目标、声明、时刻），
//     由审计 sink 立即落一行；不依赖调用方是否把错误传出来。

// ErrNetworkDenied 是「出网目标不在声明内」的哨兵错误。调用方用
// errors.Is 判定「策略拒绝」与「网络本身失败」是两类不同的事。
var ErrNetworkDenied = errors.New("tools: 出网目标被拒绝")

// NetworkTarget 是一个出网目标：协议 + 主机 + 端口。
//
// 语义是精确匹配：没有通配、没有网段、没有「同主机任意端口」。Port 为 0
// 表示该协议的默认口（http 80 / https 443），因此声明 Port=0 与请求
// :80 在 http 下等价——它们本来就是同一个目标，不做区分只是少一次写错。
type NetworkTarget struct {
	Protocol string `json:"protocol"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
}

// TargetFromURL 把一次请求的 URL 折成目标（scheme / hostname / 显式端口）。
func TargetFromURL(u *url.URL) NetworkTarget {
	if u == nil {
		return NetworkTarget{}
	}
	port := 0
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err == nil {
			port = n
		}
	}
	return NetworkTarget{Protocol: u.Scheme, Host: u.Hostname(), Port: port}
}

// Validate 判定目标本身是否是一个可比较的形状（不是判定它是否被允许）。
//
// 坏声明不是放行的理由：声明里出现空主机、非 http(s) 协议、越界端口，
// 一律按「声明不可用」处理，调用方把它当成拒绝而不是忽略。
func (t NetworkTarget) Validate() error {
	protocol := strings.ToLower(strings.TrimSpace(t.Protocol))
	if protocol != "http" && protocol != "https" {
		return fmt.Errorf("协议 %q 不在 http/https 内", t.Protocol)
	}
	host := strings.TrimSpace(t.Host)
	if host == "" {
		return errors.New("主机为空")
	}
	if strings.ContainsAny(host, " /\\") || strings.Contains(host, "://") {
		return fmt.Errorf("主机 %q 不是单个主机名", t.Host)
	}
	if t.Port < 0 || t.Port > 65535 {
		return fmt.Errorf("端口 %d 越界", t.Port)
	}
	return nil
}

// EffectivePort 返回比较时使用的端口：显式端口优先，0 按协议默认口。
func (t NetworkTarget) EffectivePort() int {
	if t.Port != 0 {
		return t.Port
	}
	switch strings.ToLower(strings.TrimSpace(t.Protocol)) {
	case "http":
		return 80
	case "https":
		return 443
	default:
		return 0
	}
}

// String 渲染成 `协议://主机:端口`，用于审计与错误文案。
func (t NetworkTarget) String() string {
	return fmt.Sprintf("%s://%s:%d", strings.ToLower(strings.TrimSpace(t.Protocol)),
		strings.TrimSpace(t.Host), t.EffectivePort())
}

// Matches 判定两个目标是否同一个。协议、主机（大小写不敏感、忽略末尾点）、
// 生效端口三者全等才算命中；任一项不同都算「声明外」。
func (t NetworkTarget) Matches(other NetworkTarget) bool {
	if !strings.EqualFold(strings.TrimSpace(t.Protocol), strings.TrimSpace(other.Protocol)) {
		return false
	}
	if !strings.EqualFold(strings.TrimSuffix(t.Host, "."), strings.TrimSuffix(other.Host, ".")) {
		return false
	}
	return t.EffectivePort() == other.EffectivePort()
}

// NetworkDeclarer 由需要出网的工具实现。
//
// 声明是**工具自身**的属性（它知道自己的客户端指向哪里），不是调用方给的
// 参数：调用方能改的东西不能当授权依据。
type NetworkDeclarer interface {
	DeclareNetwork() []NetworkTarget
}

// DeclaredNetworkTargets 取出工具的出网声明。
//
// 第二个返回值表示「工具是否声明过」：false 与「声明了空集合」在语义上
// 都是「没有允许的目标」，调用方不得把 false 当成「不受限」。
func DeclaredNetworkTargets(t Tool) ([]NetworkTarget, bool) {
	d, ok := t.(NetworkDeclarer)
	if !ok {
		return nil, false
	}
	return append([]NetworkTarget(nil), d.DeclareNetwork()...), true
}

// 拒绝种类。审计里按这个值区分「谁没声明」「声明了但越界」。
const (
	// NetworkDenialNoPermit 表示执行上下文里没有出网许可（不是工具调用）。
	NetworkDenialNoPermit = "no_permit"
	// NetworkDenialUndeclared 表示工具根本没有声明出网目标。
	NetworkDenialUndeclared = "undeclared"
	// NetworkDenialOutOfScope 表示目标不在工具的声明内。
	NetworkDenialOutOfScope = "out_of_scope"
	// NetworkDenialInvalidTarget 表示请求里的目标本身不可解析（坏 URL 等）。
	NetworkDenialInvalidTarget = "invalid_target"
)

// NetworkDenial 是一次出网拒绝的结构化记录（审计材料 + 错误）。
//
// 它同时回答四个问题：谁（由审计行的 capability 列给出，见
// DenialSink）、哪个工具（Tool）、想访问什么（Target）、何时被拒（At）。
type NetworkDenial struct {
	// Tool 是被调用工具的名字。
	Tool string `json:"tool"`
	// Target 是被拒绝的目标（已渲染，如 http://127.0.0.1:8081）。
	Target string `json:"target"`
	// Declared 是拒绝时生效的声明集合（排障不需要再翻配置）。
	Declared []string `json:"declared"`
	// Kind 见上面的 NetworkDenial* 常量。
	Kind string `json:"kind"`
	// At 是拒绝时刻（UTC）。
	At time.Time `json:"at"`
}

// Error 把四要素写进文案：排障与审计都直接读这一句。
func (d *NetworkDenial) Error() string {
	at := d.At
	if at.IsZero() {
		at = time.Now().UTC()
	}
	declared := "无（工具未声明出网目标）"
	if len(d.Declared) > 0 {
		declared = strings.Join(d.Declared, ", ")
	}
	return fmt.Sprintf(
		"tools: 工具 %q 的出网请求被拒绝（kind=%s）：目标 %q 不在声明内；声明：%s；拒绝时刻 %s",
		d.Tool, d.Kind, d.Target, declared, at.UTC().Format(time.RFC3339))
}

// Unwrap 让调用方用 errors.Is(err, ErrNetworkDenied) 分类。
func (d *NetworkDenial) Unwrap() error { return ErrNetworkDenied }

// NetworkDenialSink 是拒绝留痕的落点（生产为 *ai.AuditGate → ai.mcp_tool_calls）。
//
// 返回错误时**拒绝依然成立**：留痕失败不会让请求变成放行，只会让错误里多带
// 一条「这次拒绝没记下来」。
type NetworkDenialSink interface {
	RecordNetworkDenial(ctx context.Context, denial *NetworkDenial) error
}

// networkPermit 是 Registry.Execute 绑进 context 的出网许可。
//
// 许可只描述「这个工具声明了什么」，不描述「调用方想要什么」——后者是攻击面。
type networkPermit struct {
	tool     string
	targets  []NetworkTarget
	declared bool
}

type networkPermitKey struct{}

// WithNetworkPermit 把工具的出网声明绑进 context（Registry.Execute 调用）。
func WithNetworkPermit(ctx context.Context, tool string, targets []NetworkTarget, declared bool) context.Context {
	return context.WithValue(ctx, networkPermitKey{}, networkPermit{
		tool:     tool,
		targets:  append([]NetworkTarget(nil), targets...),
		declared: declared,
	})
}

// networkPermitFrom 取出许可；第二个返回值 false 表示「不在工具执行上下文」。
func networkPermitFrom(ctx context.Context) (networkPermit, bool) {
	permit, ok := ctx.Value(networkPermitKey{}).(networkPermit)
	return permit, ok
}

type networkCallerKey struct{}

// WithNetworkCaller 把调用主体（capability）绑进 context。
//
// 出网闸门在运行期拒绝时需要它来回答「谁」：工具名与目标闸门自己知道，
// 主体只有调用面知道（MCP Server 的 capability）。
func WithNetworkCaller(ctx context.Context, capability string) context.Context {
	return context.WithValue(ctx, networkCallerKey{}, capability)
}

// NetworkCallerFrom 取出调用主体；空串表示调用面没有提供主体。
func NetworkCallerFrom(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	capability, _ := ctx.Value(networkCallerKey{}).(string)
	return capability
}

// networkArgKeys 是会被当作「出网目标」消费的入参名。
//
// 工具自己的客户端指向哪里由声明负责；这些键是**调用方**能塞进来的目标，
// 也就是 SSRF 的入口（V-39.P6）。未知的键不在这里猜语义——schema 校验
// 会拦掉契约外的字段。
var networkArgKeys = []string{"url", "endpoint", "base_url"}

// CheckNetworkArgs 在执行前校验入参里可被调用方指定的出网目标。
//
// 这是「声明之外一律拒」的静态一半：命中即拒绝，工具一行代码都不执行。
// 动态一半是 NetworkGuard（真实连接时再判一次），两层都不能省——静态层
// 挡住「参数里塞目标」，动态层挡住「工具代码自己换了目标」。
func CheckNetworkArgs(tool string, targets []NetworkTarget, declared bool, args map[string]interface{}) error {
	for _, key := range networkArgKeys {
		value, ok := args[key]
		if !ok || value == nil {
			continue
		}
		raw, ok := value.(string)
		if !ok {
			// 非字符串交给 schema 校验拒绝；这里不猜测语义。
			continue
		}
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || !u.IsAbs() || u.Host == "" {
			return &NetworkDenial{
				Tool: tool, Target: raw, Declared: renderTargets(targets),
				Kind: NetworkDenialInvalidTarget, At: time.Now().UTC(),
			}
		}
		target := TargetFromURL(u)
		if !declared {
			return &NetworkDenial{
				Tool: tool, Target: target.String(), Declared: nil,
				Kind: NetworkDenialUndeclared, At: time.Now().UTC(),
			}
		}
		if !containsTarget(targets, target) {
			return &NetworkDenial{
				Tool: tool, Target: target.String(), Declared: renderTargets(targets),
				Kind: NetworkDenialOutOfScope, At: time.Now().UTC(),
			}
		}
	}
	return nil
}

// checkTarget 按一份许可判定目标是否放行；返回 nil 表示命中声明。
func checkTarget(permit networkPermit, target NetworkTarget) *NetworkDenial {
	if !permit.declared {
		return &NetworkDenial{
			Tool: permit.tool, Target: target.String(),
			Kind: NetworkDenialUndeclared, At: time.Now().UTC(),
		}
	}
	if err := target.Validate(); err != nil {
		return &NetworkDenial{
			Tool: permit.tool, Target: target.String(), Declared: renderTargets(permit.targets),
			Kind: NetworkDenialInvalidTarget, At: time.Now().UTC(),
		}
	}
	if !containsTarget(permit.targets, target) {
		return &NetworkDenial{
			Tool: permit.tool, Target: target.String(), Declared: renderTargets(permit.targets),
			Kind: NetworkDenialOutOfScope, At: time.Now().UTC(),
		}
	}
	return nil
}

// containsTarget 判定目标是否精确命中声明集合。
//
// 声明本身坏掉（Validate 失败）时不参与匹配：一条写坏的声明不应该顺手
// 允许任何请求。
func containsTarget(targets []NetworkTarget, target NetworkTarget) bool {
	for _, declared := range targets {
		if declared.Validate() != nil {
			continue
		}
		if declared.Matches(target) {
			return true
		}
	}
	return false
}

// renderTargets 渲染声明集合（用于审计与错误文案）。
func renderTargets(targets []NetworkTarget) []string {
	if len(targets) == 0 {
		return nil
	}
	out := make([]string, 0, len(targets))
	for _, t := range targets {
		out = append(out, t.String())
	}
	return out
}
