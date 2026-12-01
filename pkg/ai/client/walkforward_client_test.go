package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
)

// walkForwardReportBody 照 core `domain.WalkForwardReport` 的线上形状，
// 并带上 V-27 起并入 200 响应的 `leakage_control` 自证块。
const walkForwardReportBody = `{
	"strategy_id":"expression_template",
	"universe":"csi300",
	"windows":[{"window_index":0,"train_start":"2021-01-01","train_end":"2022-12-31",
		"test_start":"2023-01-01","test_end":"2023-12-31",
		"train_sharpe":1.4,"test_sharpe":1.1,"test_return":0.08,"test_max_drawdown":-0.05,"oos_vs_train":0.79}],
	"avg_test_sharpe":1.1,"avg_test_return":0.08,"avg_test_max_drawdown":-0.05,
	"avg_degradation":0.79,"pass_rate":1,"overall_pass":true,
	"std_test_sharpe":0,"std_degradation":0,
	"overfit_score":0.2,"prob_no_overfit":0.8,"stability_score":0.9,
	"leakage_control":{
		"purge_embargo":{"purge_days":5,"embargo_days":2,"gap_days":7,"source":"request"},
		"test_window_lock":{"locked":true,"digest":"sha256:abc","folds":3,"issuer":"core.walkforward","issued_at":"2026-12-01T00:00:00Z"},
		"oos_valid":true,"oos_status":"locked"}
}`

// TestRunWalkForward_RequestShapeAndDecode 钉住 `POST /api/walkforward` 的
// 提交形状（QT-17 S3-c-3 / D24 第 8 类）：strategy_params、walk_forward_params
// 与**必填**的 purge_embargo 都要在请求体里，响应按 domain.WalkForwardReport
// + leakage_control 解。
func TestRunWalkForward_RequestShapeAndDecode(t *testing.T) {
	stub, rawURL := newStubServer(t, walkForwardReportBody)
	c := NewBacktestClient(rawURL, WithInsecureLoopback())

	outcome, err := c.RunWalkForward(context.Background(), WalkForwardRequest{
		Strategy:       "expression_template",
		StockPool:      []string{"600000.SH"},
		StartDate:      "2021-01-01",
		EndDate:        "2023-12-31",
		StrategyParams: map[string]any{"signal_expr": "close > 50"},
		WalkForwardParams: domain.WalkForwardParams{
			TrainDays: iptr(250), TestDays: iptr(60), StepDays: iptr(60),
		},
		PurgeEmbargo: PurgeEmbargo{PurgeDays: 5, EmbargoDays: 2},
	})
	if err != nil {
		t.Fatalf("RunWalkForward: %v", err)
	}
	report := outcome.Report
	if report == nil {
		t.Fatal("outcome.Report 不能为 nil")
	}

	req := stub.lastRequest(t)
	if req.Method != http.MethodPost || req.Path != "/api/walkforward" {
		t.Fatalf("期望 POST /api/walkforward，实际 %s %s", req.Method, req.Path)
	}

	var body map[string]any
	if err := json.Unmarshal(req.Body, &body); err != nil {
		t.Fatalf("请求体不是 JSON: %v", err)
	}
	if body["strategy"] != "expression_template" {
		t.Errorf("strategy = %v，want expression_template", body["strategy"])
	}
	params, _ := body["strategy_params"].(map[string]any)
	if params["signal_expr"] != "close > 50" {
		t.Errorf("strategy_params.signal_expr = %v，want close > 50", params["signal_expr"])
	}
	// contracts v0.13.0 起 `domain.WalkForwardParams` 有 json tag（v0.14.0 是我们的 pin）：
	// 线上键是 snake_case。此前无 tag ⇒ 序列化出 `TrainDays`，core 的解码 DTO 只认
	// `train_days`，**整段静默丢弃并按 250/60/60 跑** —— 也就是说升级前自定义窗口从没生效。
	// 这里钉 snake_case，钉的是「窗口参数真的到了 core」。
	wfp, _ := body["walk_forward_params"].(map[string]any)
	if wfp["train_days"] != float64(250) || wfp["test_days"] != float64(60) ||
		wfp["step_days"] != float64(60) {
		t.Errorf("walk_forward_params = %v，窗口参数没提交对（键必须是 snake_case）", wfp)
	}
	// AD-5（contracts v0.17.0）：四个窗口字段是 *int 且**没有 omitempty** ——
	// 未提供在线上是 `null`，不是「省略键」。这里钉住这个差别，免得把两件事混成一件。
	if v, ok := wfp["min_train_days"]; !ok || v != nil {
		t.Errorf("min_train_days = %v（present=%v），未提供时应为 null 而不是 0", v, ok)
	}
	// 隔离带是 core 的必填项：键名必须逐字对齐（缺键 ⇒ core 400 且无报告）。
	pe, ok := body["purge_embargo"].(map[string]any)
	if !ok {
		t.Fatalf("请求体缺 purge_embargo（core 会 400）: %v", body)
	}
	if pe["purge_days"] != float64(5) || pe["embargo_days"] != float64(2) {
		t.Errorf("purge_embargo = %v，隔离带没提交对", pe)
	}

	if report.StrategyID != "expression_template" || len(report.Windows) != 1 {
		t.Fatalf("报告解码不对: %+v", report)
	}
	if report.AvgTestSharpe != 1.1 || report.Windows[0].TestSharpe != 1.1 {
		t.Errorf("窗口指标没透传: %+v", report.Windows[0])
	}

	// 自证块必须一起解出来：只有 locked + oos_valid 才能当样本外证据。
	lc := outcome.LeakageControl
	if lc == nil {
		t.Fatal("leakage_control 没解出来")
	}
	if !lc.Sealed() {
		t.Errorf("期望 locked+valid，实际 oos_valid=%v oos_status=%q", lc.OOSValid, lc.OOSStatus)
	}
	if lc.PurgeEmbargo.PurgeDays != 5 || lc.PurgeEmbargo.EmbargoDays != 2 || lc.PurgeEmbargo.GapDays != 7 {
		t.Errorf("隔离带自证块没透传: %+v", lc.PurgeEmbargo)
	}
	if !lc.TestWindowLock.Locked || lc.TestWindowLock.Folds != 3 {
		t.Errorf("测试窗锁自证块没透传: %+v", lc.TestWindowLock)
	}
}

// TestRunWalkForward_WindowParamsTriState 钉 AD-5 的三态线上形状（contracts v0.17.0）：
// 未提供 ⇒ `null`（域类型四个字段没有 omitempty，键仍在）；显式 0 ⇒ `0` 原样发出
// （窗口 0 由 core 判 400，客户端不「兜底成正数」）；正常值 ⇒ 数字逐字段进 wire。
// 三态的意义就在这：nil 不能折成 0，0 也不能被当成「没提供」。
func TestRunWalkForward_WindowParamsTriState(t *testing.T) {
	cases := []struct {
		name   string
		params domain.WalkForwardParams
		want   map[string]any
	}{
		{
			name:   "未提供 = null",
			params: domain.WalkForwardParams{},
			want: map[string]any{
				"train_days": nil, "test_days": nil, "step_days": nil, "min_train_days": nil,
			},
		},
		{
			name:   "显式 0 原样发出",
			params: domain.WalkForwardParams{TrainDays: iptr(0)},
			want: map[string]any{
				"train_days": float64(0), "test_days": nil, "step_days": nil, "min_train_days": nil,
			},
		},
		{
			name:   "逐字段进 wire",
			params: domain.WalkForwardParams{TrainDays: iptr(180), TestDays: iptr(45), StepDays: iptr(45), MinTrainDays: iptr(120)},
			want: map[string]any{
				"train_days": float64(180), "test_days": float64(45),
				"step_days": float64(45), "min_train_days": float64(120),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub, rawURL := newStubServer(t, walkForwardReportBody)
			c := NewBacktestClient(rawURL, WithInsecureLoopback())
			_, err := c.RunWalkForward(context.Background(), WalkForwardRequest{
				Strategy: "s", StartDate: "2021-01-01", EndDate: "2023-12-31",
				WalkForwardParams: tc.params,
				PurgeEmbargo:      PurgeEmbargo{PurgeDays: 5},
			})
			if err != nil {
				t.Fatalf("RunWalkForward: %v", err)
			}
			var body map[string]any
			if err := json.Unmarshal(stub.lastRequest(t).Body, &body); err != nil {
				t.Fatalf("请求体不是 JSON: %v", err)
			}
			wfp, ok := body["walk_forward_params"].(map[string]any)
			if !ok {
				t.Fatalf("请求体缺 walk_forward_params: %v", body)
			}
			for key, want := range tc.want {
				got, present := wfp[key]
				if !present {
					t.Errorf("walk_forward_params 缺键 %q（域类型无 omitempty，nil 应发 null）: %v", key, wfp)
					continue
				}
				if got != want {
					t.Errorf("walk_forward_params[%q] = %v，want %v", key, got, want)
				}
			}
		})
	}
}

// iptr 取地址，用于三态字段（nil 与 0 必须能分别表达）。
func iptr(v int) *int { return &v }

// TestRunWalkForward_MissingLeakageControl 钉住「响应没有自证块」不是「默认有效」：
// 客户端只如实报告缺块（nil），是否可用由工具层按未锁定判定。
func TestRunWalkForward_MissingLeakageControl(t *testing.T) {
	_, rawURL := newStubServer(t, `{"strategy_id":"s","windows":[],"avg_test_sharpe":1.0}`)
	c := NewBacktestClient(rawURL, WithInsecureLoopback())

	outcome, err := c.RunWalkForward(context.Background(), WalkForwardRequest{
		Strategy: "s", StartDate: "2021-01-01", EndDate: "2023-12-31",
		PurgeEmbargo: PurgeEmbargo{PurgeDays: 5},
	})
	if err != nil {
		t.Fatalf("RunWalkForward: %v", err)
	}
	if outcome.LeakageControl != nil {
		t.Fatalf("响应没带 leakage_control 时不能编一个默认块: %+v", outcome.LeakageControl)
	}
	if (&WalkForwardLeakageControl{}).Sealed() {
		t.Error("零值自证块不能算 sealed")
	}
}

func TestRunWalkForward_Non200IsError(t *testing.T) {
	stub, rawURL := newStubServer(t, `{"error":"invalid strategy_params","code":"invalid_argument"}`)
	stub.setStatus(http.StatusBadRequest)
	c := NewBacktestClient(rawURL, WithInsecureLoopback())

	_, err := c.RunWalkForward(context.Background(), WalkForwardRequest{
		Strategy: "expression_template", StartDate: "2021-01-01", EndDate: "2023-12-31",
	})
	if err == nil {
		t.Fatal("400 必须变成 error")
	}
	if !strings.Contains(err.Error(), "400") || !strings.Contains(err.Error(), "invalid strategy_params") {
		t.Errorf("错误必须带上状态码与 core 的原文，got %v", err)
	}
}

// TestRunWalkForward_RejectionNamesOffendingField 钉住 400 的回读口径：
// core 的 `{"error": "..."}` 文案点名了哪一项不合法，本仓不得把它概括成
// 「请求失败」。隔离带三项拒绝（缺失 / 负数 / 两项皆 0）逐一验。
func TestRunWalkForward_RejectionNamesOffendingField(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		body     string
		wantWord string
	}{
		{
			name:     "隔离带缺失",
			status:   http.StatusBadRequest,
			body:     `{"error":"purge_embargo is required: 未配置隔离带的 walk-forward 报告 gap=0，不得作为样本外证据；请给出 purge_days / embargo_days（合计 ≥1 个交易日）","code":"invalid_argument"}`,
			wantWord: "purge_embargo is required",
		},
		{
			name:     "purge_days 为负",
			status:   http.StatusBadRequest,
			body:     `{"error":"purge_days 不能为负：-1","code":"invalid_argument"}`,
			wantWord: "purge_days 不能为负",
		},
		{
			name:     "两项皆 0",
			status:   http.StatusBadRequest,
			body:     `{"error":"purge/embargo 已配置但 purge_days 与 embargo_days 都是 0 —— 等于没有隔离带","code":"invalid_argument"}`,
			wantWord: "purge_days 与 embargo_days 都是 0",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub, rawURL := newStubServer(t, tc.body)
			stub.setStatus(tc.status)
			c := NewBacktestClient(rawURL, WithInsecureLoopback())

			_, err := c.RunWalkForward(context.Background(), WalkForwardRequest{
				Strategy: "s", StartDate: "2021-01-01", EndDate: "2023-12-31",
			})
			if err == nil {
				t.Fatal("400 必须变成 error")
			}
			if !errors.Is(err, ErrWalkForwardRejected) {
				t.Errorf("应当可判定为 ErrWalkForwardRejected，got %v", err)
			}
			if !strings.Contains(err.Error(), tc.wantWord) {
				t.Errorf("错误必须点名非法项 %q，got %v", tc.wantWord, err)
			}
			var rejected *WalkForwardRejectedError
			if !errors.As(err, &rejected) || rejected.StatusCode != http.StatusBadRequest {
				t.Errorf("状态码没带出来: %v", err)
			}
		})
	}
}

// TestBacktestClient_ForwardsInboundToken 钉住 QT-17 S3-c-3 的凭证口径：
// 入站请求的 JWT 放进 ctx 后，客户端以调用者身份转发；没有 token 且未开
// loopback 开发模式时 fail-closed（请求根本不发出）。
func TestBacktestClient_ForwardsInboundToken(t *testing.T) {
	stub, rawURL := newStubServer(t, completedFlatBody)
	c := NewBacktestClient(rawURL, WithTokenFromContext())

	ctx := WithBearerTokenInContext(context.Background(), "jwt-from-inbound")
	_, err := c.RunBacktest(ctx, BacktestRequest{
		Strategy: "momentum", StockPool: []string{"600000.SH"},
		StartDate: "2024-01-01", EndDate: "2024-06-01",
		InitialCapital: testCapital,
	})
	if err != nil {
		t.Fatalf("RunBacktest: %v", err)
	}
	if got := stub.lastRequest(t).Auth; got != "Bearer jwt-from-inbound" {
		t.Errorf("Authorization = %q，want 入站 token 被转发", got)
	}
}

func TestBacktestClient_NoTokenFailsClosed(t *testing.T) {
	stub, rawURL := newStubServer(t, completedFlatBody)
	c := NewBacktestClient(rawURL, WithTokenFromContext())

	_, err := c.RunBacktest(context.Background(), BacktestRequest{
		Strategy: "momentum", StockPool: []string{"600000.SH"},
		StartDate: "2024-01-01", EndDate: "2024-06-01",
		InitialCapital: testCapital,
	})
	if err == nil {
		t.Fatal("没有凭证时必须 fail-closed")
	}
	if stub.hits() != 0 {
		t.Errorf("凭证缺失时不应发出请求，实际发了 %d 次", stub.hits())
	}
}

func TestBearerTokenFromContext_EmptyIsNoop(t *testing.T) {
	ctx := context.Background()
	if got := BearerTokenFromContext(ctx); got != "" {
		t.Fatalf("空 ctx 应返回空串，got %q", got)
	}
	if got := BearerTokenFromContext(WithBearerTokenInContext(ctx, "  ")); got != "" {
		t.Fatalf("只有空白字符不应变成凭证，got %q", got)
	}
}
