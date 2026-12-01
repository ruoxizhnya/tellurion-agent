// Package mcp 是 agent 的 MCP（Model Context Protocol）服务面。
//
// V-39（ADR-049 / 重裁）的关键约束：协议栈尚未选型，因此这里**不实现**传输
// 层与 JSON-RPC 帧，只先落地「谁被允许做什么、不允许时怎么拒绝」这一层语义。
// 首个切片只启用只读 Server（见 server.go）：写工具即使出现在注册表里也不
// 对外暴露，不存在「先降级成只读再放行」的中间态。
package mcp

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// ErrCapabilityDenied 是越权调用的哨兵错误。调用方用 errors.Is 判定「拒绝
// （策略不允许）」与「不可用（能力未启用）」是两类不同的事。
var ErrCapabilityDenied = errors.New("mcp: capability denied")

// Denial 是一次越权的结构化记录（审计材料）。
//
// Kind 固定为 tool / path / data_scope / capability 之一：分别表示工具不在
// 白名单、路径不在白名单、数据域不在白名单、以及请求的能力主体根本不存在。
// Field 是被拒的入参字段名（路径/数据域越权时），Subject 是被拒的对象本身。
// Allowed 是被拒时**生效的允许集合**——排障时不需要再去翻配置。
type Denial struct {
	Capability string   `json:"capability"`
	Kind       string   `json:"kind"`
	Field      string   `json:"field,omitempty"`
	Subject    string   `json:"subject"`
	Allowed    []string `json:"allowed"`
}

// Unwrap 让调用方用 errors.Is(err, ErrCapabilityDenied) 分类。
func (d *Denial) Unwrap() error { return ErrCapabilityDenied }

func (d *Denial) Error() string {
	switch d.Kind {
	case "capability":
		return fmt.Sprintf("mcp: 未知的调用主体 %q：没有为该主体登记 capability，已拒绝", d.Capability)
	case "tool":
		return fmt.Sprintf(
			"mcp: 主体 %q 无权调用工具 %q（允许的只读工具：%s），已拒绝",
			d.Capability, d.Subject, renderAllowed(d.Allowed))
	case "path":
		return fmt.Sprintf(
			"mcp: 主体 %q 的入参 %q 越权：路径 %q 不在允许前缀内（允许：%s），已拒绝",
			d.Capability, d.Field, d.Subject, renderAllowed(d.Allowed))
	case "data_scope":
		return fmt.Sprintf(
			"mcp: 主体 %q 的入参 %q 越权：数据域 %q 不在允许集合内（允许：%s），已拒绝",
			d.Capability, d.Field, d.Subject, renderAllowed(d.Allowed))
	default:
		return fmt.Sprintf("mcp: 主体 %q 的调用被拒绝（kind=%s, subject=%q）", d.Capability, d.Kind, d.Subject)
	}
}

// Capability 是一个 MCP 调用主体（客户端 / 外部 agent）的能力声明。
//
// 这是一个**新增模型**，不是 kit/authz 的改造：kit 的 authz 回答「这个主体
// 是谁、能不能进这个面」，这里回答「进来之后能动哪些工具 / 路径 / 数据域」。
// 两者正交，不互相替代。
//
// 语义（拒绝式，fail-closed）：
//   - Tools 为空 ⇒ 任何工具都拒绝；只接受精确名字，不做通配；
//   - Paths 为空 ⇒ 任何带路径参数的调用都拒绝；非绝对路径一律拒绝；
//   - DataScopes 为空 ⇒ 任何带数据域参数的调用都拒绝；
//   - MaxCallsPerMin <= 0 ⇒ 本层不加额外限额（限额仍可在外层限流器上叠加）。
type Capability struct {
	// Name 是能力主体名（审计里的 capability 列）。必须唯一且非空。
	Name string
	// Tools 是允许调用的工具名白名单（精确匹配）。
	Tools []string
	// Paths 是允许访问的目录前缀（绝对路径）。
	Paths []string
	// DataScopes 是允许访问的数据域（如 universe / exchange 的取值）。
	DataScopes []string
	// MaxCallsPerMin 是该主体的每分钟调用上限；0 表示本层不额外限额。
	MaxCallsPerMin int
}

// CheckTool 判定工具是否在该主体的白名单里。
//
// 不在白名单 ⇒ *Denial（ErrCapabilityDenied），**不**退化成「按只读放行」：
// 越权的正确结果是拒绝，让调用方看到明确的边界，而不是拿到一个被悄悄降级
// 的执行结果。
func (c *Capability) CheckTool(name string) error {
	for _, allowed := range c.Tools {
		if allowed == name {
			return nil
		}
	}
	return &Denial{
		Capability: c.Name,
		Kind:       "tool",
		Subject:    name,
		Allowed:    append([]string(nil), c.Tools...),
	}
}

// CheckArgs 对一次调用的入参做路径与数据域校验。
//
// 只检查本包认识的语义字段（见 pathArgKeys / dataScopeArgKeys）：这些字段
// 是「会触碰沙箱外资源」的入参名，其余字段由 V-39.P2 的 schema 校验负责
// 结构性检查。未知字段不在这里放行也不在这里拒绝——它会在 schema 校验被拒。
//
// 顺序固定（先路径、后数据域，各自按声明顺序），同一份入参必然得到同一条
// 违规记录，便于审计与断言。
func (c *Capability) CheckArgs(args map[string]interface{}) error {
	for _, key := range pathArgKeys {
		value, ok := args[key]
		if !ok || value == nil {
			continue
		}
		path, ok := value.(string)
		if !ok {
			// 非字符串的路径入参交给 schema 校验拒绝；这里不猜测语义。
			continue
		}
		if err := c.CheckPath(path); err != nil {
			var denial *Denial
			if errors.As(err, &denial) {
				denial.Field = key
			}
			return err
		}
	}
	for _, key := range dataScopeArgKeys {
		value, ok := args[key]
		if !ok || value == nil {
			continue
		}
		scope, ok := value.(string)
		if !ok {
			continue
		}
		if err := c.CheckDataScope(scope); err != nil {
			var denial *Denial
			if errors.As(err, &denial) {
				denial.Field = key
			}
			return err
		}
	}
	return nil
}

// CheckPath 判定路径是否落在白名单前缀内。
//
// 判定用清洗后的绝对路径做前缀比较，且前缀必须落在目录边界上
// （/srv/data 允许 /srv/data/a.csv，不允许 /srv/data-evil）。因此
// 「/srv/data/../../etc/passwd」这类穿越在 Clean 之后就落在白名单外，
// 不依赖调用方先做字符串过滤。
func (c *Capability) CheckPath(path string) error {
	if len(c.Paths) == 0 {
		return &Denial{Capability: c.Name, Kind: "path", Subject: path, Allowed: nil}
	}
	if !filepath.IsAbs(path) {
		return &Denial{Capability: c.Name, Kind: "path", Subject: path, Allowed: append([]string(nil), c.Paths...)}
	}
	cleaned := filepath.Clean(path)
	for _, root := range c.Paths {
		if !filepath.IsAbs(root) {
			continue
		}
		base := filepath.Clean(root)
		if cleaned == base || strings.HasPrefix(cleaned, base+string(filepath.Separator)) {
			return nil
		}
	}
	return &Denial{Capability: c.Name, Kind: "path", Subject: path, Allowed: append([]string(nil), c.Paths...)}
}

// CheckDataScope 判定数据域是否在白名单内（精确匹配）。
func (c *Capability) CheckDataScope(scope string) error {
	for _, allowed := range c.DataScopes {
		if allowed == scope {
			return nil
		}
	}
	return &Denial{
		Capability: c.Name,
		Kind:       "data_scope",
		Subject:    scope,
		Allowed:    append([]string(nil), c.DataScopes...),
	}
}

// pathArgKeys 是会被当作文件系统路径消费的入参名（口径来自现有工具与沙箱
// 接口：copilot 的 working_dir、research 的 file、以及通用的 path/dir）。
var pathArgKeys = []string{"path", "file", "file_path", "dir", "working_dir"}

// dataScopeArgKeys 是会被当作数据域消费的入参名。
var dataScopeArgKeys = []string{"data_scope", "universe", "exchange"}

// renderAllowed 渲染允许集合；空集合显式写「无」，避免日志里出现一个空白
// 让人误以为是「没限制」。
func renderAllowed(allowed []string) string {
	if len(allowed) == 0 {
		return "无"
	}
	out := append([]string(nil), allowed...)
	sort.Strings(out)
	return strings.Join(out, ", ")
}
