package client

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
)

// 本文件是 `AGENT-DEFECT-WIRE-JSON-TAG` 的**消费侧**守卫（contracts 侧的反射守卫在
// `tellurion-contracts/conformance/wire_tags_test.go`，自 v0.15.0 起随 pin 发布）。
//
// 缺陷原文：`domain.WalkForwardParams` 在 v0.12.0 及以前无 json tag，本仓直接序列化
// 契约类型，wire 键因此是 Go 字段名 `TrainDays` / `TestDays` / `StepDays`；core 的解码
// DTO 只认 snake_case，未知键被静默忽略，四个窗口参数全部落零后回落默认 250/60/60
// —— 没有报错、没有日志。修复提交 `2bdfd81` 改钉了 `train_days`，但当时没有一条断言
// 能挡住「键又漂回 Go 字段名」。这里的断言就是那条防线：**只认精确的 snake_case 键集合，
// 出现任何 Go 字段名形状的键即红**。

// walkForwardParamsWireKeys 是 `domain.WalkForwardParams` 在 contracts v0.17.0 的线上键
// 集合。名单是显式的：新增/删除窗口字段必须先改这里，否则精确键集合断言会挡住。
var walkForwardParamsWireKeys = []string{"train_days", "test_days", "step_days", "min_train_days"}

// walkForwardParamsTagTable 把 Go 字段名映射到期望的线上键，用于反射腿；
// 与 walkForwardParamsWireKeys 一样是**可审计**的登记表。
var walkForwardParamsTagTable = map[string]string{
	"TrainDays":    "train_days",
	"TestDays":     "test_days",
	"StepDays":     "step_days",
	"MinTrainDays": "min_train_days",
}

// purgeEmbargoWireKeys 是 `PurgeEmbargo` 的线上键集合（core 的必填隔离带）。
var purgeEmbargoWireKeys = []string{"purge_days", "embargo_days"}

// TestWire_WalkForwardRequestSnakeCaseAndTriState 钉住 `POST /api/walkforward` 请求体：
//
//  1. 每一层的键集合**精确**（不多不少）——多一个未登记键就是「字段静默消失」的复发；
//  2. 结构层不出现 Go 字段名形状的键（`TrainDays` / `WalkForwardParams` …）；
//  3. 窗口四字段保持 contracts v0.17.0 的三态：未提供 ⇒ `null`（键仍在）、显式 0 ⇒ `0`、
//     正常值 ⇒ 数字逐字段进 wire。nil 不能折成 0，0 也不能被当成「没提供」。
//
// 「没有登录键就跳过断言」是这里最容易被写成的假绿，所以三态值用 `present` 判定：
// 键缺席直接报错，nil 与 0 分别比对。
func TestWire_WalkForwardRequestSnakeCaseAndTriState(t *testing.T) {
	baseReq := WalkForwardRequest{
		Strategy:          "expression_template",
		StartDate:         "2021-01-01",
		EndDate:           "2023-12-31",
		InitialCapital:    1_000_000,
		PurgeEmbargo:      PurgeEmbargo{PurgeDays: 5},
		WalkForwardParams: domain.WalkForwardParams{},
	}

	cases := []struct {
		name      string
		req       WalkForwardRequest
		wantTop   []string
		wantWFP   map[string]any
		wantPurge map[string]any
	}{
		{
			name: "窗口逐字段进 wire",
			req: func() WalkForwardRequest {
				r := baseReq
				r.StockPool = []string{"600000.SH"}
				r.StrategyParams = map[string]any{"signal_expr": "close > 50"}
				r.WalkForwardParams = domain.WalkForwardParams{
					TrainDays: iptr(180), TestDays: iptr(45), StepDays: iptr(45), MinTrainDays: iptr(120),
				}
				r.PurgeEmbargo = PurgeEmbargo{PurgeDays: 5, EmbargoDays: 2}
				return r
			}(),
			wantTop: []string{
				"strategy", "stock_pool", "start_date", "end_date", "initial_capital",
				"strategy_params", "walk_forward_params", "purge_embargo",
			},
			wantWFP: map[string]any{
				"train_days": float64(180), "test_days": float64(45),
				"step_days": float64(45), "min_train_days": float64(120),
			},
			wantPurge: map[string]any{"purge_days": float64(5), "embargo_days": float64(2)},
		},
		{
			name:    "未提供窗口 = null（不是 0、也不是省略键）",
			req:     baseReq,
			wantTop: []string{"strategy", "start_date", "end_date", "initial_capital", "walk_forward_params", "purge_embargo"},
			wantWFP: map[string]any{
				"train_days": nil, "test_days": nil, "step_days": nil, "min_train_days": nil,
			},
			wantPurge: map[string]any{"purge_days": float64(5), "embargo_days": float64(0)},
		},
		{
			name: "显式 0 原样发出",
			req: func() WalkForwardRequest {
				r := baseReq
				r.WalkForwardParams = domain.WalkForwardParams{TrainDays: iptr(0)}
				return r
			}(),
			wantTop: []string{"strategy", "start_date", "end_date", "initial_capital", "walk_forward_params", "purge_embargo"},
			wantWFP: map[string]any{
				"train_days": float64(0), "test_days": nil, "step_days": nil, "min_train_days": nil,
			},
			wantPurge: map[string]any{"purge_days": float64(5), "embargo_days": float64(0)},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub, rawURL := newStubServer(t, walkForwardReportBody)
			c := NewBacktestClient(rawURL, WithInsecureLoopback())

			if _, err := c.RunWalkForward(context.Background(), tc.req); err != nil {
				t.Fatalf("RunWalkForward: %v", err)
			}

			var body map[string]any
			if err := json.Unmarshal(stub.lastRequest(t).Body, &body); err != nil {
				t.Fatalf("请求体不是 JSON: %v", err)
			}

			if v := wireKeyViolations("request", body, tc.wantTop); len(v) > 0 {
				t.Errorf("请求体键集合不符：%s", strings.Join(v, "；"))
			}
			if v := goFieldNameViolations("request", body); len(v) > 0 {
				t.Errorf("请求体出现 Go 字段名形状的键（该字段没有显式 json tag，core 会静默丢弃）：%s",
					strings.Join(v, "；"))
			}

			wfp, ok := body["walk_forward_params"].(map[string]any)
			if !ok {
				t.Fatalf("请求体缺 walk_forward_params 对象: %v", body)
			}
			if v := wireKeyViolations("walk_forward_params", wfp, walkForwardParamsWireKeys); len(v) > 0 {
				t.Errorf("窗口参数键集合不符：%s", strings.Join(v, "；"))
			}
			if v := goFieldNameViolations("walk_forward_params", wfp); len(v) > 0 {
				t.Errorf("窗口参数出现 Go 字段名形状的键：%s", strings.Join(v, "；"))
			}
			for key, want := range tc.wantWFP {
				got, present := wfp[key]
				if !present {
					t.Errorf("walk_forward_params 缺键 %q（未提供时应发 null，键不能省略；显式 0 时也不能被吞掉）: %v",
						key, wfp)
					continue
				}
				if got != want {
					t.Errorf("walk_forward_params[%q] = %v，want %v", key, got, want)
				}
			}

			pe, ok := body["purge_embargo"].(map[string]any)
			if !ok {
				t.Fatalf("请求体缺 purge_embargo 对象（core 的必填项）: %v", body)
			}
			if v := wireKeyViolations("purge_embargo", pe, purgeEmbargoWireKeys); len(v) > 0 {
				t.Errorf("隔离带键集合不符：%s", strings.Join(v, "；"))
			}
			if v := goFieldNameViolations("purge_embargo", pe); len(v) > 0 {
				t.Errorf("隔离带出现 Go 字段名形状的键：%s", strings.Join(v, "；"))
			}
			for key, want := range tc.wantPurge {
				got, present := pe[key]
				if !present {
					t.Errorf("purge_embargo 缺键 %q（无 omitempty，零值也要发出）: %v", key, pe)
					continue
				}
				if got != want {
					t.Errorf("purge_embargo[%q] = %v，want %v", key, got, want)
				}
			}
		})
	}
}

// TestWire_WalkForwardParamsTagsAreExplicitSnakeCase 是反射腿：在**消费点**复查
// `domain.WalkForwardParams` 的显式 tag。线上形状的端到端断言在上面那条测试里，
// 这一条负责把「为什么红」说清楚——tag 缺失或键名漂移时直接点名字段路径。
//
// 也钉住「没有 omitempty」：四个字段是 *int 且无 omitempty 才是三态；补上 omitempty
// 会让未提供变成「省略键」，对端解码成 nil 看起来一样，但 wire 上少了一键，
// 「nil 发 null」这条契约就名存实亡。
func TestWire_WalkForwardParamsTagsAreExplicitSnakeCase(t *testing.T) {
	typ := reflect.TypeOf(domain.WalkForwardParams{})
	var exports int
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if f.PkgPath != "" { // 未导出字段不进 wire
			continue
		}
		exports++

		raw, ok := f.Tag.Lookup("json")
		if !ok {
			t.Errorf("domain.WalkForwardParams.%s 没有显式 json tag：wire 键会退化成 Go 字段名，对端静默丢弃",
				f.Name)
			continue
		}
		parts := strings.Split(raw, ",")
		key := parts[0]
		wantKey, registered := walkForwardParamsTagTable[f.Name]
		if !registered {
			t.Errorf("domain.WalkForwardParams.%s 未登记在消费侧契约表（当前 tag key=%q）：新增 wire 字段必须先登记期望键",
				f.Name, key)
			continue
		}
		if key != wantKey {
			t.Errorf("domain.WalkForwardParams.%s 的 json 键 = %q，want %q（键一旦漂移，core 会静默丢弃整项）",
				f.Name, key, wantKey)
		}
		for _, opt := range parts[1:] {
			if opt == "omitempty" {
				t.Errorf("domain.WalkForwardParams.%s 带 omitempty：未提供时应发 null 而不是省略键，三态被打破",
					f.Name)
			}
		}
	}
	if exports != len(walkForwardParamsTagTable) {
		t.Errorf("domain.WalkForwardParams 有 %d 个导出字段，消费侧契约表登记 %d 个 —— 新增/删除字段必须同步本守卫",
			exports, len(walkForwardParamsTagTable))
	}
}

// TestWire_GuardCatchesGoFieldNames 是守卫自身的在案破坏验证：把缺陷当时的形状
// （`TrainDays` 与 snake_case 混在一起、少一个键）喂给同一条断言，必须被判红。
// 没有这一条，上面那些「不出现 Go 键」的断言可能只是空转（扫不到 = 永远绿）。
func TestWire_GuardCatchesGoFieldNames(t *testing.T) {
	defective := map[string]any{
		"TrainDays": float64(250), "test_days": float64(60), "step_days": float64(60),
		// 缺陷当时是四个 Go 字段名；这里只留一个 Go 键并漏掉 min_train_days，
		// 一次覆盖「未登记键」「缺键」「Go 字段名」三种违规。
	}
	got := wireKeyViolations("walk_forward_params", defective, walkForwardParamsWireKeys)
	if len(got) == 0 {
		t.Fatalf("精确键集合断言没发现缺陷形状: %v", defective)
	}
	joined := strings.Join(got, "；")
	for _, want := range []string{"TrainDays", "min_train_days"} {
		if !strings.Contains(joined, want) {
			t.Errorf("违规报告应点名 %q，实际 %s", want, joined)
		}
	}
	if v := goFieldNameViolations("walk_forward_params", defective); len(v) == 0 {
		t.Fatalf("Go 字段名断言没发现 TrainDays: %v", defective)
	}

	healthy := map[string]any{
		"train_days": nil, "test_days": nil, "step_days": nil, "min_train_days": nil,
	}
	if v := wireKeyViolations("walk_forward_params", healthy, walkForwardParamsWireKeys); len(v) != 0 {
		t.Fatalf("精确键集合断言对合法三态形状误报: %s", strings.Join(v, "；"))
	}
	if v := goFieldNameViolations("walk_forward_params", healthy); len(v) != 0 {
		t.Fatalf("Go 字段名断言对合法 snake_case 形状误报: %s", strings.Join(v, "；"))
	}
}

// wireKeyViolations 返回键集合与期望清单的差异（缺键 / 多键），按字典序便于比对。
func wireKeyViolations(path string, got map[string]any, want []string) []string {
	expected := make(map[string]bool, len(want))
	for _, key := range want {
		expected[key] = true
	}
	var missing, extra []string
	for _, key := range want {
		if _, ok := got[key]; !ok {
			missing = append(missing, key)
		}
	}
	for key := range got {
		if !expected[key] {
			extra = append(extra, key)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)

	var violations []string
	if len(missing) > 0 {
		violations = append(violations, path+" 缺键: "+strings.Join(missing, ", "))
	}
	if len(extra) > 0 {
		violations = append(violations, path+" 多出未登记键: "+strings.Join(extra, ", "))
	}
	return violations
}

// goFieldNameViolations 返回结构层里「Go 字段名形状」的键（首字母大写）。
// 无 tag 的结构体被序列化时，键就长这样；core 的解码 DTO 只认 snake_case。
func goFieldNameViolations(path string, m map[string]any) []string {
	var violations []string
	for key := range m {
		if key == "" {
			continue
		}
		r, _ := utf8.DecodeRuneInString(key)
		if unicode.IsUpper(r) {
			violations = append(violations, path+"."+key)
		}
	}
	sort.Strings(violations)
	return violations
}
