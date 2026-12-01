package tools

// V-02.P6「模型输出隔离」的判据测试（E-V02-1）。
//
// 控制面（模型 / AI）的输出只能以**参数**进入工具；一旦参数里夹带可执行载荷
// （SQL、shell、代码块、订单指令），就不许执行。这里的断言分两层：
//
//  1. 返回值：结构化错误（`*PayloadViolation`）带命中的 tool / field / kind / marker，
//     便于审计留证；
//  2. 执行路径：用的是带调用计数的 fakeTool —— 命中时调用次数必须为 **0**。
//     只返回错误、但工具照样跑了，等于没挡住（这是本用例存在的理由）。

import (
	"context"
	"errors"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// probeSchema 让 payload 用例的 fake 工具接受它自己那份入参。
//
// V-39.P2 起 Registry.Execute 会按 Parameters() 校验入参：本文件关心的是
// **载荷检测**（谁先拦、拦完是否执行），不是 schema 本身，所以 fake 工具的
// 契约按入参动态铺开（字段同名、非必填），避免把载荷用例变成 schema 用例。
// 被拦截的用例根本走不到 schema 校验（载荷检测在先），这里的类型只是为了让
// 合法入参能顺利通过。
func probeSchema(args map[string]interface{}) []Parameter {
	names := make([]string, 0, len(args))
	for name := range args {
		names = append(names, name)
	}
	sort.Strings(names)

	params := make([]Parameter, 0, len(names))
	for _, name := range names {
		params = append(params, Parameter{Name: name, Type: probeType(args[name]), Required: false})
	}
	return params
}

func probeType(v interface{}) string {
	switch v.(type) {
	case []string:
		return "[]string"
	case bool:
		return "bool"
	case int, int32, int64:
		return "int"
	case float32, float64:
		return "float"
	default:
		// string / nil / 嵌套结构：载荷用例里它们都会被拦在执行之前，
		// 声明成 string 只是让「合法」分支有可校验的契约。
		return "string"
	}
}

// TestNoExecutablePayload pins the rejection contract and the blocked
// execution path for executable payloads in tool arguments.
func TestNoExecutablePayload(t *testing.T) {
	t.Parallel()

	// exec runs one tool call through the Registry (the production
	// execution path) and hands back the recorder for side-effect
	// assertions.
	exec := func(t *testing.T, toolName string, args map[string]interface{}) (*fakeTool, error) {
		t.Helper()
		reg := NewRegistry()
		recorder := newFakeTool(toolName)
		recorder.params = probeSchema(args)
		recorder.execResult = "ran"
		require.NoError(t, reg.Register(recorder))
		_, err := reg.Execute(context.Background(), toolName, args)
		return recorder, err
	}

	// assertBlocked asserts both halves: zero side effects AND the
	// structured error.
	//
	// 断言顺序有意为之：先查副作用计数，再查错误。反过来写的话，「先返回一个错误、
	// 然后照样把工具跑掉」的实现也能骗过前一条 —— 而「命中即不落副作用」正是本点
	// 的判据（要证明执行真的被阻断，不是只返回了错误）。
	assertBlocked := func(t *testing.T, toolName string, args map[string]interface{}, wantKind, wantField string) {
		t.Helper()
		recorder, err := exec(t, toolName, args)

		assert.Equal(t, 0, recorder.callCount(),
			"the Tool must NOT run: reporting an error after executing is not isolation")

		require.Error(t, err, "an executable payload must never reach the Tool")
		assert.ErrorIs(t, err, ErrExecutablePayload, "the failure must be distinguishable via errors.Is")

		var violation *PayloadViolation
		require.True(t, errors.As(err, &violation), "the error must be structured (errors.As *PayloadViolation), got %T", err)
		assert.Equal(t, toolName, violation.Tool)
		assert.Equal(t, wantKind, violation.Kind)
		assert.Equal(t, wantField, violation.Field, "the violation must name the offending argument for audit")
		assert.NotEmpty(t, violation.Marker, "the violation must carry the matched marker")
		assert.Contains(t, err.Error(), violation.Marker, "the message must surface the marker for the audit log")
	}

	cases := []struct {
		name      string
		tool      string
		args      map[string]interface{}
		wantKind  string
		wantField string
	}{
		{
			name:      "sql statement",
			tool:      "save_strategy",
			args:      map[string]interface{}{"name": "momentum", "description": "'; DROP TABLE ai.strategy; --"},
			wantKind:  "sql",
			wantField: "description",
		},
		{
			name:      "sql select (case insensitive)",
			tool:      "save_factor",
			args:      map[string]interface{}{"name": "f1", "description": "SeLeCt * FROM ai.factor"},
			wantKind:  "sql",
			wantField: "description",
		},
		{
			name:      "shell command",
			tool:      "save_strategy",
			args:      map[string]interface{}{"name": "x", "description": "clean up: rm -rf /var/lib"},
			wantKind:  "shell",
			wantField: "description",
		},
		{
			name:      "code block",
			tool:      "save_factor",
			args:      map[string]interface{}{"name": "f2", "description": "```python\nimport os\nos.system('id')\n```"},
			wantKind:  "code",
			wantField: "description",
		},
		{
			name:      "order directive",
			tool:      "backtest.run",
			args:      map[string]interface{}{"strategy_name": "momo", "note": "buy 100 shares of 000001.SZ at market"},
			wantKind:  "directive",
			wantField: "note",
		},
		{
			name:      "nested list argument",
			tool:      "factor.compute",
			args:      map[string]interface{}{"expression": "close/mean(close,20)", "symbols": []string{"600000.SH", "000001.SZ; DELETE FROM ai.run"}},
			wantKind:  "sql",
			wantField: "symbols[1]",
		},
		{
			name: "nested map argument",
			tool: "validate_factor",
			args: map[string]interface{}{
				"expression": "close/mean(close,20)",
				"meta":       map[string]interface{}{"source": "note", "payload": "eval(1+1)"},
			},
			wantKind:  "code",
			wantField: "meta.payload",
		},
		{
			name: "interface list of maps",
			tool: "backtest.run",
			args: map[string]interface{}{
				"strategy_name": "momo",
				"filters": []interface{}{
					map[string]interface{}{"field": "close"},
					map[string]interface{}{"where": "1=1; DELETE FROM ai.run"},
				},
			},
			wantKind:  "sql",
			wantField: "filters[1].where",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertBlocked(t, tc.tool, tc.args, tc.wantKind, tc.wantField)
		})
	}

	// Legit arguments must be untouched: the guard is a rejection filter,
	// not a semantic change to the Tools.
	legit := []struct {
		name string
		tool string
		args map[string]interface{}
	}{
		{
			name: "plain scalar arguments",
			tool: "backtest.run",
			args: map[string]interface{}{
				"strategy_name": "dual_momentum_csi300",
				"start_date":    "2024-01-01",
				"end_date":      "2024-12-31",
				"initial_cash":  1000000.0,
				"windows":       5,
				"strict":        true,
			},
		},
		{
			name: "factor expression and symbol list",
			tool: "factor.compute",
			args: map[string]interface{}{
				"expression": "close/mean(close,20)",
				"symbols":    []string{"600000.SH", "000001.SZ"},
			},
		},
		{
			name: "nil and non-string values",
			tool: "list_factors",
			args: map[string]interface{}{"limit": 100, "ratio": 0.25, "dry_run": false, "cursor": nil},
		},
		{
			name: "nil args",
			tool: "strategy.list",
			args: nil,
		},
	}
	for _, tc := range legit {
		tc := tc
		t.Run("legit/"+tc.name, func(t *testing.T) {
			t.Parallel()
			recorder, err := exec(t, tc.tool, tc.args)
			require.NoError(t, err, "legitimate arguments must pass the guard")
			assert.Equal(t, 1, recorder.callCount(), "a legitimate call must still execute exactly once")
		})
	}

	// The scan is value-based: parameter *names* are schema-controlled and
	// must not be mistaken for payloads.
	t.Run("argument names are not scanned", func(t *testing.T) {
		t.Parallel()
		recorder, err := exec(t, "data.ohlcv", map[string]interface{}{
			"select_field": "close",
			"update_mode":  true,
		})
		require.NoError(t, err)
		assert.Equal(t, 1, recorder.callCount())
	})

	// Empty strings carry nothing; rejecting them would be pure noise.
	t.Run("empty strings pass", func(t *testing.T) {
		t.Parallel()
		recorder, err := exec(t, "strategy.get", map[string]interface{}{"name": ""})
		require.NoError(t, err)
		assert.Equal(t, 1, recorder.callCount())
	})
}
