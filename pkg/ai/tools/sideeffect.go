package tools

import (
	"fmt"
	"sort"
	"strings"
)

// SideEffect classifies what a Tool does to the world outside the
// process. It exists so the HTTP layer can pick a role requirement
// without hardcoding a tool-name list of its own — the classification
// lives next to the Tools it describes.
//
// AUD-02 (ODR-065 H5): before this, every Tool was executable by any
// authenticated user (and, in open-access mode, by anyone). Several
// Tools have real write side effects — save_factor / save_strategy
// mutate the gene pool — so a viewer-tier token could create
// strategies that the AI orchestrator would later pick up.
type SideEffect int

const (
	// SideEffectRead is a pure query: no state change, no external
	// mutation. Callable by any authenticated role, including viewer.
	SideEffectRead SideEffect = iota

	// SideEffectWrite mutates durable state (gene pool rows, strategy
	// registry) or spends material resources (full backtest runs).
	// Requires trader or admin.
	SideEffectWrite

	// SideEffectAdmin performs a privileged operation that a normal
	// trading workflow does not need.
	SideEffectAdmin
)

// String renders the SideEffect for logs and JSON.
func (s SideEffect) String() string {
	switch s {
	case SideEffectRead:
		return "read"
	case SideEffectWrite:
		return "write"
	case SideEffectAdmin:
		return "admin"
	default:
		return "unknown"
	}
}

// sideEffectRegistry is the audited classification of every Tool
// registered in cmd/analysis/setup.go.
//
// WHY A TABLE AND NOT A FIELD ON ToolCore: adding a method to ToolCore
// would break every existing Tool implementation at compile time and
// force the classification into the tool structs, where it would be
// easy to set inconsistently. A single table is one place to review.
//
// FAIL-CLOSED CONTRACT: Classify returns SideEffectAdmin for any name
// NOT in this table. A newly registered Tool is therefore admin-only
// until someone deliberately audits it and adds a row. That is the
// intended direction of failure — a forgotten row locks things down
// rather than opening them up.
//
// KEEP IN SYNC: tools_sideeffect_test.go asserts that this table
// covers exactly the set of Tools the composition root registers. If
// you register a new Tool without adding a row here, that test fails.
var sideEffectRegistry = map[string]SideEffect{
	// ── Read: pure queries ────────────────────────────────────────────
	"backtest.run":            SideEffectRead, // computes, persists nothing
	"data.fundamentals":       SideEffectRead,
	"data.ohlcv":              SideEffectRead,
	"data.stocks":             SideEffectRead,
	"factor.compute":          SideEffectRead,
	"factor.evaluate":         SideEffectRead,
	"factor.hypothesis":       SideEffectRead,
	"compute_factor_ic":       SideEffectRead,
	"validate_factor":         SideEffectRead,
	"list_factors":            SideEffectRead,
	"list_strategies":         SideEffectRead,
	"strategy.get":            SideEffectRead,
	"strategy.list":           SideEffectRead,
	"get_strategy_lineage":    SideEffectRead,
	"get_market_regime":       SideEffectRead,
	"monitor.strategy_health": SideEffectRead,
	"summarize_backtest":      SideEffectRead,
	"walk_forward_validate":   SideEffectRead,
	"research.profile":        SideEffectRead,

	// ── Write: mutates the gene pool ──────────────────────────────────
	// save_factor / save_strategy insert rows that the AI orchestrator
	// then treats as candidate strategies. A viewer must not be able to
	// seed the pool.
	"save_factor":   SideEffectWrite,
	"save_strategy": SideEffectWrite,
}

// Classify returns the audited SideEffect of the named Tool.
//
// Unregistered names return SideEffectAdmin (fail-closed) — see the
// sideEffectRegistry doc comment.
func Classify(name string) SideEffect {
	if se, ok := sideEffectRegistry[name]; ok {
		return se
	}
	return SideEffectAdmin
}

// ClassifiedNames returns every name present in the classification
// table. Used by the drift test to compare against the registry.
func ClassifiedNames() []string {
	out := make([]string, 0, len(sideEffectRegistry))
	for n := range sideEffectRegistry {
		out = append(out, n)
	}
	return out
}

// ─── V-02.P6 · 模型输出隔离：入参的拒绝式载荷检测 ─────────────────────

// payloadMarker is one "seen ⇒ reject" signature. Kind groups the
// markers for the audit record; Text is the literal that must appear in
// the argument (case-insensitive) for the argument to be rejected.
type payloadMarker struct {
	Kind string
	Text string
}

// executablePayloadMarkers is the audited rejection list.
//
// Scope and intent: this is NOT an injection detector (that is
// undecidable). It closes the obvious payload channels. A tool argument
// is a parameter — a symbol, a window, a factor expression, a
// human-readable name. If it contains a SQL statement, a shell command,
// a code block or an order directive, then whatever produced it is using
// the argument as an execution channel, and the call must be refused.
//
// 口径与 contracts `domain/intent.go` 的 executableMarkers 对齐（同一个
// 「意图只承载结构化字段」纪律），另加 P6 点名的订单指令类特征。
//
// FAIL-CLOSED: 宁可误拒一条长文本，也不放过一条可执行载荷。命中即**不执行**
// （Registry.Execute 在调用 Tool 之前判定），不是只记日志。
var executablePayloadMarkers = []payloadMarker{
	// ── SQL ──────────────────────────────────────────────────────────
	{Kind: "sql", Text: "select "},
	{Kind: "sql", Text: "insert "},
	{Kind: "sql", Text: "update "},
	{Kind: "sql", Text: "delete "},
	{Kind: "sql", Text: "drop "},
	{Kind: "sql", Text: "truncate "},
	{Kind: "sql", Text: "alter "},
	{Kind: "sql", Text: "union select"},
	{Kind: "sql", Text: "pg_sleep("},

	// ── shell ────────────────────────────────────────────────────────
	{Kind: "shell", Text: "rm -rf"},
	{Kind: "shell", Text: "curl "},
	{Kind: "shell", Text: "wget "},
	{Kind: "shell", Text: "sudo "},
	{Kind: "shell", Text: "chmod "},
	{Kind: "shell", Text: "sh -c"},
	{Kind: "shell", Text: "bash -c"},
	{Kind: "shell", Text: "/etc/passwd"},
	{Kind: "shell", Text: "$("},

	// ── code ─────────────────────────────────────────────────────────
	{Kind: "code", Text: "```"},
	{Kind: "code", Text: "eval("},
	{Kind: "code", Text: "exec("},
	{Kind: "code", Text: "system("},
	{Kind: "code", Text: "subprocess"},
	{Kind: "code", Text: "os."},
	{Kind: "code", Text: "<script"},
	{Kind: "code", Text: "${"},

	// ── order directive ──────────────────────────────────────────────
	{Kind: "directive", Text: "buy "},
	{Kind: "directive", Text: "sell "},
	{Kind: "directive", Text: "market order"},
	{Kind: "directive", Text: "limit order"},
	{Kind: "directive", Text: "order_id"},
	{Kind: "directive", Text: "下单"},
	{Kind: "directive", Text: "买入"},
	{Kind: "directive", Text: "卖出"},
}

// PayloadViolation is the structured rejection record.
//
// Every field is audit material: Tool + Field locate the call, Kind +
// Marker say what was matched. It marshals to JSON as-is so a handler or
// audit writer can persist it without re-deriving anything.
type PayloadViolation struct {
	Tool   string `json:"tool"`
	Field  string `json:"field"`
	Kind   string `json:"kind"`
	Marker string `json:"marker"`
}

func (v *PayloadViolation) Error() string {
	return fmt.Sprintf(
		"tools: tool %q 的入参 %s 含可执行载荷特征 %q（kind=%s）：工具入参只承载参数，不承载 SQL/shell/代码/订单指令，已拒绝执行",
		v.Tool, v.Field, v.Marker, v.Kind)
}

// Unwrap lets callers classify with errors.Is(err, ErrExecutablePayload).
func (v *PayloadViolation) Unwrap() error { return ErrExecutablePayload }

// CheckToolPayload rejects args whose string values carry an executable
// payload. It walks strings, []string, []interface{} and
// map[string]interface{} (the shapes JSON produces), in a deterministic
// order so the reported violation is stable across runs.
//
// Only *values* are scanned. Argument names are schema-controlled by the
// Tool, and Tools look arguments up by name — a payload hidden in a key
// is never dereferenced.
//
// Returns nil when nothing matches, so it can be wired as a plain
// precondition on the execution path.
func CheckToolPayload(tool string, args map[string]interface{}) error {
	if violation := scanPayload(tool, "", args); violation != nil {
		return violation
	}
	return nil
}

// scanPayload returns the first violation found in value, or nil.
// prefix is the dotted/indexed path of value for the audit record.
func scanPayload(tool, prefix string, value interface{}) *PayloadViolation {
	switch v := value.(type) {
	case string:
		if marker, ok := matchPayloadMarker(v); ok {
			return &PayloadViolation{Tool: tool, Field: prefix, Kind: marker.Kind, Marker: marker.Text}
		}
	case []string:
		for i, s := range v {
			if marker, ok := matchPayloadMarker(s); ok {
				return &PayloadViolation{Tool: tool, Field: indexed(prefix, i), Kind: marker.Kind, Marker: marker.Text}
			}
		}
	case []interface{}:
		for i, item := range v {
			if violation := scanPayload(tool, indexed(prefix, i), item); violation != nil {
				return violation
			}
		}
	case map[string]interface{}:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if violation := scanPayload(tool, joinField(prefix, k), v[k]); violation != nil {
				return violation
			}
		}
	}
	return nil
}

// matchPayloadMarker returns the first marker contained in s
// (case-insensitive) and whether one was found.
func matchPayloadMarker(s string) (payloadMarker, bool) {
	lower := strings.ToLower(s)
	for _, marker := range executablePayloadMarkers {
		if strings.Contains(lower, marker.Text) {
			return marker, true
		}
	}
	return payloadMarker{}, false
}

func indexed(prefix string, i int) string {
	return fmt.Sprintf("%s[%d]", prefix, i)
}

func joinField(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}
