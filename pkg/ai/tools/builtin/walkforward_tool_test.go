package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"tellurion-agent/pkg/ai/tools"
)

// ─── mock WalkForwardRunner ────────────────────────────────────────────

// mockWFRunner is a test double for the WalkForwardRunner interface.
// It records the last call's arguments and returns either a canned
// outcome or an error.
type mockWFRunner struct {
	report  *domain.WalkForwardReport
	control *LeakageControl
	err     error

	// Recorded call arguments.
	lastStrategy string
	lastPool     []string
	lastStart    string
	lastEnd      string
	lastParams   domain.WalkForwardParams
	lastBand     PurgeEmbargo
	calls        int
}

func (m *mockWFRunner) RunWalkForward(
	ctx context.Context,
	strategyName string,
	stockPool []string,
	startDate, endDate string,
	params domain.WalkForwardParams,
	band PurgeEmbargo,
) (*WalkForwardOutcome, error) {
	m.calls++
	m.lastStrategy = strategyName
	m.lastPool = stockPool
	m.lastStart = startDate
	m.lastEnd = endDate
	m.lastParams = params
	m.lastBand = band
	if m.err != nil {
		return nil, m.err
	}
	report := m.report
	if report == nil {
		// Default canned report.
		report = &domain.WalkForwardReport{
			StrategyID:     strategyName,
			Windows:        []*domain.WalkForwardResult{{WindowIndex: 0, TrainSharpe: 1.2, TestSharpe: 0.9, TestReturn: 0.08, TestMaxDrawdown: -0.05, OOSvsTrain: 0.75}},
			AvgTestSharpe:  0.9,
			AvgTestReturn:  0.08,
			AvgDegradation: 0.75,
			OverfitScore:   0.25,
			OverallPass:    true,
			PassRate:       1.0,
		}
	}
	control := m.control
	if control == nil {
		// 默认回一份「已锁定」的自证块；要模拟未锁定/缺块，显式给 control。
		control = lockedControl(5, 2)
	}
	return &WalkForwardOutcome{Report: report, LeakageControl: control}, nil
}

// lockedControl 是 core 在「隔离带已配 + 测试窗已锁定」时回的自证块。
func lockedControl(purgeDays, embargoDays int) *LeakageControl {
	return &LeakageControl{
		PurgeEmbargo: PurgeEmbargoAttestation{
			PurgeDays:   purgeDays,
			EmbargoDays: embargoDays,
			GapDays:     purgeDays + embargoDays,
			Source:      "request",
		},
		TestWindowLock: TestWindowLockAttestation{
			Locked:   true,
			Digest:   "sha256:test",
			Folds:    3,
			Issuer:   "core.walkforward",
			IssuedAt: "2026-12-01T00:00:00Z",
		},
		OOSValid:  true,
		OOSStatus: OOSStatusLocked,
	}
}

// baseWalkForwardArgs 是命中参数校验的最小合法入参（隔离带必须显式给出）。
func baseWalkForwardArgs() map[string]interface{} {
	return map[string]interface{}{
		"strategy_name": "momentum",
		"stock_pool":    []string{"000001.SZ"},
		"start_date":    "2020-01-01",
		"end_date":      "2024-01-01",
		"purge_days":    5,
		"embargo_days":  2,
	}
}

// ─── Name / Description / Parameters / OutputSchema ────────────────────

func TestWalkForwardValidateTool_Name(t *testing.T) {
	tt := NewWalkForwardValidateTool(&mockWFRunner{})
	assert.Equal(t, "walk_forward_validate", tt.Name())
}

func TestWalkForwardValidateTool_Description(t *testing.T) {
	tt := NewWalkForwardValidateTool(&mockWFRunner{})
	desc := tt.Description()
	assert.NotEmpty(t, desc)
	assert.Contains(t, desc, "walk-forward")
	assert.Contains(t, desc, "L4 gate")
}

func TestWalkForwardValidateTool_Parameters(t *testing.T) {
	tt := NewWalkForwardValidateTool(&mockWFRunner{})
	params := tt.Parameters()
	require.Len(t, params, 8)

	// First 4 are required, then 2 optional with defaults, then the 2
	// required leakage-band params (no default — core rejects a missing band).
	required := []string{"strategy_name", "stock_pool", "start_date", "end_date"}
	for i, name := range required {
		assert.Equal(t, name, params[i].Name, "param %d name", i)
		assert.True(t, params[i].Required, "param %q should be required", name)
	}

	assert.Equal(t, "train_days", params[4].Name)
	assert.False(t, params[4].Required)
	assert.Equal(t, 250, params[4].Default)

	assert.Equal(t, "test_days", params[5].Name)
	assert.False(t, params[5].Required)
	assert.Equal(t, 60, params[5].Default)

	// 隔离带必须显式给出：无默认值。
	for i, name := range []string{"purge_days", "embargo_days"} {
		p := params[6+i]
		assert.Equal(t, name, p.Name)
		assert.True(t, p.Required, "param %q 必须必填（core 拒绝缺省隔离带）", name)
		assert.Nil(t, p.Default, "param %q 不能有默认值", name)
	}
}

func TestWalkForwardValidateTool_OutputSchema(t *testing.T) {
	tt := NewWalkForwardValidateTool(&mockWFRunner{})
	schema := tt.OutputSchema()
	assert.Equal(t, "object", schema.Type)
	require.NotEmpty(t, schema.Fields)

	expected := map[string]bool{
		"strategy_id":     true,
		"num_windows":     true,
		"avg_test_sharpe": true,
		"avg_degradation": true,
		"overfit_score":   true,
		"overall_pass":    true,
		"pass_rate":       true,
		"windows":         true,
		// V-27 leakage-control attestation.
		"leakage_control": true,
		"oos_conclusion":  true,
		// L4 GateDecision fields.
		"level":          true,
		"passed":         true,
		"reason":         true,
		"recommendation": true,
	}
	for _, f := range schema.Fields {
		delete(expected, f.Name)
	}
	assert.Empty(t, expected, "missing fields in schema: %v", expected)
}

// ─── Execute happy path ─────────────────────────────────────────────────

func TestWalkForwardValidateTool_Execute_HappyPath(t *testing.T) {
	canned := &domain.WalkForwardReport{
		StrategyID:     "momentum",
		Windows:        []*domain.WalkForwardResult{{WindowIndex: 0, TrainSharpe: 1.5, TestSharpe: 1.1, TestReturn: 0.12, TestMaxDrawdown: -0.07, OOSvsTrain: 0.73}},
		AvgTestSharpe:  1.1,
		AvgDegradation: 0.73,
		OverfitScore:   0.2,
		OverallPass:    true,
		PassRate:       1.0,
	}
	runner := &mockWFRunner{report: canned}
	tt := NewWalkForwardValidateTool(runner)

	args := map[string]interface{}{
		"strategy_name": "momentum",
		"stock_pool":    []string{"000001.SZ", "600000.SH"},
		"start_date":    "2020-01-01",
		"end_date":      "2024-01-01",
		"purge_days":    5,
		"embargo_days":  2,
	}

	result, err := tt.Execute(context.Background(), args)
	require.NoError(t, err)
	require.NotNil(t, result)

	summary, ok := result.(*walkForwardSummary)
	require.True(t, ok, "result should be *walkForwardSummary, got %T", result)
	assert.Equal(t, "momentum", summary.StrategyID)
	assert.Equal(t, 1, summary.NumWindows)
	assert.InDelta(t, 1.1, summary.AvgTestSharpe, 1e-9)
	assert.InDelta(t, 0.73, summary.AvgDegradation, 1e-9)
	assert.True(t, summary.OverallPass)
	assert.InDelta(t, 1.0, summary.PassRate, 1e-9)
	require.Len(t, summary.Windows, 1)
	assert.InDelta(t, 1.5, summary.Windows[0].TrainSharpe, 1e-9)
	assert.InDelta(t, 1.1, summary.Windows[0].TestSharpe, 1e-9)

	// L4 GateDecision: gap = 1 - 0.73 = 0.27 <= 0.30 AND oosSharpe=1.1 >= 0.30 → pass.
	// 前提是泄漏控制已锁定：这本就是 mock 回的自证块（purge=5, embargo=2）。
	assert.Equal(t, "L4", summary.Level)
	assert.True(t, summary.Passed,
		"locked + gap=0.27<=0.30 + oosSharpe=1.1>=0.30 should pass L4")
	assert.Equal(t, GateReasonPassed, summary.Reason)
	assert.NotEmpty(t, summary.Recommendation)
	assert.Contains(t, summary.OOSConclusion, "样本外通过")

	// 自证块要透传给 LLM。
	require.NotNil(t, summary.LeakageControl)
	assert.True(t, summary.LeakageControl.OOSValid)
	assert.Equal(t, OOSStatusLocked, summary.LeakageControl.OOSStatus)
	assert.Equal(t, 7, summary.LeakageControl.PurgeEmbargo.GapDays)
	assert.True(t, summary.LeakageControl.TestWindowLock.Locked)

	// Verify runner was called with correct args.
	assert.Equal(t, 1, runner.calls)
	assert.Equal(t, "momentum", runner.lastStrategy)
	assert.Equal(t, []string{"000001.SZ", "600000.SH"}, runner.lastPool)
	assert.Equal(t, "2020-01-01", runner.lastStart)
	assert.Equal(t, "2024-01-01", runner.lastEnd)
	// AD-5（contracts v0.17.0）：窗口参数是三态，没填 ⇒ nil 交给 core 默认（250/60）。
	// 工具不再代填一个「看起来像用户填了」的数字 —— 旧断言钉住的正是这种掩盖。
	assert.Nil(t, runner.lastParams.TrainDays)
	assert.Nil(t, runner.lastParams.TestDays)
	assert.Nil(t, runner.lastParams.StepDays)
	// 隔离带必须原样交给 runner（不补默认值、不改写）。
	assert.Equal(t, PurgeEmbargo{PurgeDays: 5, EmbargoDays: 2}, runner.lastBand)
}

func TestWalkForwardValidateTool_Execute_CustomWindowSizes(t *testing.T) {
	runner := &mockWFRunner{}
	tt := NewWalkForwardValidateTool(runner)

	args := map[string]interface{}{
		"strategy_name": "momentum",
		"stock_pool":    []string{"000001.SZ"},
		"start_date":    "2020-01-01",
		"end_date":      "2024-01-01",
		"train_days":    180,
		"test_days":     45,
		"purge_days":    3,
		"embargo_days":  2,
	}

	_, err := tt.Execute(context.Background(), args)
	require.NoError(t, err)
	require.NotNil(t, runner.lastParams.TrainDays)
	assert.Equal(t, 180, *runner.lastParams.TrainDays)
	require.NotNil(t, runner.lastParams.TestDays)
	assert.Equal(t, 45, *runner.lastParams.TestDays)
	require.NotNil(t, runner.lastParams.StepDays)
	assert.Equal(t, 45, *runner.lastParams.StepDays, "step_days should equal test_days for non-overlapping windows")
	assert.Equal(t, PurgeEmbargo{PurgeDays: 3, EmbargoDays: 2}, runner.lastBand)
}

// TestWalkForwardValidateTool_Execute_PartialWindow 钉 AD-5 的「逐字段独立」：
// 只给 test_days 时，train_days 仍是「未提供」（nil），step_days 跟随 test_days
// 以保持本工具的不重叠窗口口径。
func TestWalkForwardValidateTool_Execute_PartialWindow(t *testing.T) {
	runner := &mockWFRunner{}
	args := baseWalkForwardArgs()
	args["test_days"] = 45

	_, err := NewWalkForwardValidateTool(runner).Execute(context.Background(), args)
	require.NoError(t, err)
	assert.Nil(t, runner.lastParams.TrainDays, "没给 train_days ⇒ 交给 core 默认，不代填")
	require.NotNil(t, runner.lastParams.TestDays)
	assert.Equal(t, 45, *runner.lastParams.TestDays)
	require.NotNil(t, runner.lastParams.StepDays)
	assert.Equal(t, 45, *runner.lastParams.StepDays)
}

func TestWalkForwardValidateTool_Execute_TrainDaysAsFloat(t *testing.T) {
	// JSON-decoded numbers come as float64.
	runner := &mockWFRunner{}
	tt := NewWalkForwardValidateTool(runner)

	args := map[string]interface{}{
		"strategy_name": "momentum",
		"stock_pool":    []string{"000001.SZ"},
		"start_date":    "2020-01-01",
		"end_date":      "2024-01-01",
		"train_days":    float64(200),
		"test_days":     float64(50),
		"purge_days":    float64(5),
		"embargo_days":  float64(0),
	}

	_, err := tt.Execute(context.Background(), args)
	require.NoError(t, err)
	require.NotNil(t, runner.lastParams.TrainDays)
	assert.Equal(t, 200, *runner.lastParams.TrainDays)
	require.NotNil(t, runner.lastParams.TestDays)
	assert.Equal(t, 50, *runner.lastParams.TestDays)
	assert.Equal(t, PurgeEmbargo{PurgeDays: 5, EmbargoDays: 0}, runner.lastBand)
}

// ─── Execute missing/wrong-typed args ───────────────────────────────────

func TestWalkForwardValidateTool_Execute_MissingStrategyName(t *testing.T) {
	tt := NewWalkForwardValidateTool(&mockWFRunner{})
	args := baseWalkForwardArgs()
	delete(args, "strategy_name")
	_, err := tt.Execute(context.Background(), args)
	require.Error(t, err)
	assert.True(t, errors.Is(err, tools.ErrInvalidArgs))
	assert.Contains(t, err.Error(), "strategy_name")
}

func TestWalkForwardValidateTool_Execute_MissingStockPool(t *testing.T) {
	tt := NewWalkForwardValidateTool(&mockWFRunner{})
	args := baseWalkForwardArgs()
	delete(args, "stock_pool")
	_, err := tt.Execute(context.Background(), args)
	require.Error(t, err)
	assert.True(t, errors.Is(err, tools.ErrInvalidArgs))
	assert.Contains(t, err.Error(), "stock_pool")
}

func TestWalkForwardValidateTool_Execute_MissingStartDate(t *testing.T) {
	tt := NewWalkForwardValidateTool(&mockWFRunner{})
	args := baseWalkForwardArgs()
	delete(args, "start_date")
	_, err := tt.Execute(context.Background(), args)
	require.Error(t, err)
	assert.True(t, errors.Is(err, tools.ErrInvalidArgs))
	assert.Contains(t, err.Error(), "start_date")
}

func TestWalkForwardValidateTool_Execute_MissingEndDate(t *testing.T) {
	tt := NewWalkForwardValidateTool(&mockWFRunner{})
	args := baseWalkForwardArgs()
	delete(args, "end_date")
	_, err := tt.Execute(context.Background(), args)
	require.Error(t, err)
	assert.True(t, errors.Is(err, tools.ErrInvalidArgs))
	assert.Contains(t, err.Error(), "end_date")
}

// TestWalkForwardValidateTool_Execute_MissingPurgeEmbargo 钉住「不许编默认值」：
// 缺 purge_days / embargo_days 时工具层自己拒绝，并且要说清要什么（不落到 core
// 才 400，也不按 0 跑）。
func TestWalkForwardValidateTool_Execute_MissingPurgeEmbargo(t *testing.T) {
	for _, field := range []string{"purge_days", "embargo_days"} {
		t.Run("missing_"+field, func(t *testing.T) {
			runner := &mockWFRunner{}
			tt := NewWalkForwardValidateTool(runner)
			args := baseWalkForwardArgs()
			delete(args, field)

			_, err := tt.Execute(context.Background(), args)
			require.Error(t, err)
			assert.True(t, errors.Is(err, tools.ErrInvalidArgs))
			assert.Contains(t, err.Error(), field, "错误必须点名缺了哪一项")
			assert.Contains(t, err.Error(), "隔离带必须显式给出", "错误必须说清隔离带要显式给出")
			assert.Equal(t, 0, runner.calls, "缺参时不得发起 walk-forward 请求")
		})
	}
}

// TestWalkForwardValidateTool_Execute_InvalidPurgeEmbargo 覆盖与 core Validate
// 同口径的拒绝：负数、两项皆 0。都必须在本地拒绝（不发请求）。
func TestWalkForwardValidateTool_Execute_InvalidPurgeEmbargo(t *testing.T) {
	cases := []struct {
		name        string
		purge       int
		embargo     int
		wantInError string
	}{
		{name: "purge_days 为负", purge: -1, embargo: 2, wantInError: "purge_days"},
		{name: "embargo_days 为负", purge: 2, embargo: -1, wantInError: "embargo_days"},
		{name: "两项皆 0", purge: 0, embargo: 0, wantInError: "purge_days and embargo_days are both 0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner := &mockWFRunner{}
			tt := NewWalkForwardValidateTool(runner)
			args := baseWalkForwardArgs()
			args["purge_days"] = tc.purge
			args["embargo_days"] = tc.embargo

			_, err := tt.Execute(context.Background(), args)
			require.Error(t, err)
			assert.True(t, errors.Is(err, tools.ErrInvalidArgs))
			assert.Contains(t, err.Error(), tc.wantInError)
			assert.Equal(t, 0, runner.calls, "非法隔离带不得发起请求")
		})
	}
}

func TestWalkForwardValidateTool_Execute_ZeroTrainDays(t *testing.T) {
	tt := NewWalkForwardValidateTool(&mockWFRunner{})
	args := baseWalkForwardArgs()
	args["train_days"] = 0
	_, err := tt.Execute(context.Background(), args)
	require.Error(t, err)
	assert.True(t, errors.Is(err, tools.ErrInvalidArgs))
	assert.Contains(t, err.Error(), "train_days")
}

func TestWalkForwardValidateTool_Execute_NegativeTestDays(t *testing.T) {
	tt := NewWalkForwardValidateTool(&mockWFRunner{})
	args := baseWalkForwardArgs()
	args["test_days"] = -10
	_, err := tt.Execute(context.Background(), args)
	require.Error(t, err)
	assert.True(t, errors.Is(err, tools.ErrInvalidArgs))
	assert.Contains(t, err.Error(), "test_days")
}

func TestWalkForwardValidateTool_Execute_WrongTypeTrainDays(t *testing.T) {
	tt := NewWalkForwardValidateTool(&mockWFRunner{})
	args := baseWalkForwardArgs()
	args["train_days"] = "250" // string, not int
	_, err := tt.Execute(context.Background(), args)
	require.Error(t, err)
	assert.True(t, errors.Is(err, tools.ErrInvalidArgs))
	assert.Contains(t, err.Error(), "train_days")
}

// ─── Execute runner error ───────────────────────────────────────────────

func TestWalkForwardValidateTool_Execute_RunnerError(t *testing.T) {
	runnerErr := errors.New("insufficient trading days: need 310, got 100")
	runner := &mockWFRunner{err: runnerErr}
	tt := NewWalkForwardValidateTool(runner)

	args := baseWalkForwardArgs()
	_, err := tt.Execute(context.Background(), args)
	require.Error(t, err)
	// Runner error propagates verbatim — NOT ErrInvalidArgs.
	assert.True(t, errors.Is(err, runnerErr))
	assert.False(t, errors.Is(err, tools.ErrInvalidArgs))
	assert.Contains(t, err.Error(), "walk_forward_validate")
}

// ─── summarizeWalkForwardReport unit tests ──────────────────────────────

func TestSummarizeWalkForwardReport_NilInput(t *testing.T) {
	summary := summarizeWalkForwardReport(nil, nil)
	assert.Nil(t, summary)
}

func TestSummarizeWalkForwardReport_EmptyWindows(t *testing.T) {
	report := &domain.WalkForwardReport{
		StrategyID:    "test",
		Windows:       []*domain.WalkForwardResult{},
		AvgTestSharpe: 0.5,
		OverallPass:   false,
	}
	summary := summarizeWalkForwardReport(report, lockedControl(5, 2))
	require.NotNil(t, summary)
	assert.Equal(t, "test", summary.StrategyID)
	assert.Equal(t, 0, summary.NumWindows)
	assert.Empty(t, summary.Windows)
	assert.InDelta(t, 0.5, summary.AvgTestSharpe, 1e-9)
}

func TestSummarizeWalkForwardReport_NilWindowsSkipped(t *testing.T) {
	report := &domain.WalkForwardReport{
		StrategyID: "test",
		Windows: []*domain.WalkForwardResult{
			{WindowIndex: 0, TrainSharpe: 1.0, TestSharpe: 0.8},
			nil, // should be skipped
			{WindowIndex: 2, TrainSharpe: 1.2, TestSharpe: 0.9},
		},
	}
	summary := summarizeWalkForwardReport(report, lockedControl(5, 2))
	require.NotNil(t, summary)
	require.Len(t, summary.Windows, 2, "nil windows should be skipped")
	assert.Equal(t, 0, summary.Windows[0].WindowIndex)
	assert.Equal(t, 2, summary.Windows[1].WindowIndex)
}

// ─── L4 GateDecision table-driven tests ───────────────────────────────

// TestSummarizeWalkForwardReport_L4GateDecision verifies the L4 gate logic
// across the (AvgDegradation, AvgTestSharpe) space. AvgDegradation is the
// OOS/IS Sharpe ratio (higher = less overfit); the gate uses the
// complementary "gap" measure: gap = 1 - ratio.
//
//   - pass: gap <= 0.30 AND oosSharpe >= 0.30
//   - sharpe_gap_exceeded: gap > 0.30 (priority when both fail)
//   - low_oos_sharpe: gap <= 0.30 AND oosSharpe < 0.30
//
// Also verifies that L4 `passed` may legitimately differ from the engine's
// `overall_pass` field (which uses different thresholds).
func TestSummarizeWalkForwardReport_L4GateDecision(t *testing.T) {
	cases := []struct {
		name           string
		avgDegradation float64 // OOS/IS ratio
		avgTestSharpe  float64
		engineOverall  bool // engine's OverallPass field (informational)
		wantPassed     bool
		wantReason     string
	}{
		{
			name:           "pass: low overfit + strong OOS",
			avgDegradation: 0.80, // gap = 0.20
			avgTestSharpe:  1.0,
			engineOverall:  true,
			wantPassed:     true,
			wantReason:     GateReasonPassed,
		},
		{
			name:           "pass: just below gap boundary (ratio=0.71 → gap=0.29)",
			avgDegradation: 0.71, // gap = 0.29, safely below 0.30 threshold
			avgTestSharpe:  1.0,
			engineOverall:  true,
			wantPassed:     true,
			wantReason:     GateReasonPassed,
		},
		{
			name:           "pass: boundary oosSharpe=0.30",
			avgDegradation: 0.80,
			avgTestSharpe:  0.30,
			engineOverall:  false, // engine requires > 0.5, so engine fails
			wantPassed:     true,  // but L4 gate only requires >= 0.30
			wantReason:     GateReasonPassed,
		},
		{
			name:           "fail: high overfit (gap > 0.30)",
			avgDegradation: 0.50, // gap = 0.50 > 0.30
			avgTestSharpe:  1.0,
			engineOverall:  false,
			wantPassed:     false,
			wantReason:     GateReasonSharpeGapExceeded,
		},
		{
			name:           "fail: low OOS Sharpe (gap OK)",
			avgDegradation: 0.80, // gap = 0.20 <= 0.30
			avgTestSharpe:  0.20, // < 0.30
			engineOverall:  false,
			wantPassed:     false,
			wantReason:     GateReasonLowOOSSharpe,
		},
		{
			name:           "fail: both fail → prefers sharpe_gap_exceeded",
			avgDegradation: 0.40, // gap = 0.60 > 0.30
			avgTestSharpe:  0.10, // < 0.30
			engineOverall:  false,
			wantPassed:     false,
			wantReason:     GateReasonSharpeGapExceeded,
		},
		{
			name:           "fail: zero everything (empty report)",
			avgDegradation: 0.0, // gap = 1.0 > 0.30
			avgTestSharpe:  0.0, // < 0.30
			engineOverall:  false,
			wantPassed:     false,
			wantReason:     GateReasonSharpeGapExceeded,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			report := &domain.WalkForwardReport{
				StrategyID:     "test",
				AvgTestSharpe:  tc.avgTestSharpe,
				AvgDegradation: tc.avgDegradation,
				OverallPass:    tc.engineOverall,
			}
			summary := summarizeWalkForwardReport(report, lockedControl(5, 2))
			require.NotNil(t, summary)
			assert.Equal(t, "L4", summary.Level)
			assert.Equal(t, tc.wantPassed, summary.Passed,
				"passed: degr=%.3f oosSharpe=%.3f", tc.avgDegradation, tc.avgTestSharpe)
			assert.Equal(t, tc.wantReason, summary.Reason,
				"reason: degr=%.3f oosSharpe=%.3f", tc.avgDegradation, tc.avgTestSharpe)
			assert.NotEmpty(t, summary.Recommendation, "recommendation should always be non-empty")
			// Engine's OverallPass should be preserved as-is (informational).
			assert.Equal(t, tc.engineOverall, summary.OverallPass,
				"overall_pass should be preserved from engine without modification")
		})
	}
}

// TestSummarizeWalkForwardReport_L4GateDecision_NaNDegradation covers the
// NaN-safe path: if AvgDegradation is NaN (e.g. all windows had zero
// train Sharpe), the gate fails with gap=1.0 → sharpe_gap_exceeded.
func TestSummarizeWalkForwardReport_L4GateDecision_NaNDegradation(t *testing.T) {
	report := &domain.WalkForwardReport{
		StrategyID:     "test",
		AvgTestSharpe:  1.0,
		AvgDegradation: math.NaN(),
		OverallPass:    false,
	}
	summary := summarizeWalkForwardReport(report, lockedControl(5, 2))
	require.NotNil(t, summary)
	assert.Equal(t, "L4", summary.Level)
	assert.False(t, summary.Passed, "NaN degradation should fail L4")
	assert.Equal(t, GateReasonSharpeGapExceeded, summary.Reason,
		"NaN degradation → gap=1.0 > 0.30 → sharpe_gap_exceeded")
}

// TestSummarizeWalkForwardReport_UndefinedMetricsExplicit 钉住消费端口径（2026-12-01 裁决）：
// core 现在把 NaN 导成 null 并在对象上附 undefined_metrics；null 解回 float64 会落 0，
// 所以摘要**不能**拿 0 去算 gap（那等于把「未定义」伪装成「零衰减 = 最好」）。
// 必须读显式清单、按未定义处理，并把原因带出来给 LLM 看。
func TestSummarizeWalkForwardReport_UndefinedMetricsExplicit(t *testing.T) {
	// 走真实的线上形状：null + undefined_metrics，而不是在进程内直接塞 NaN。
	raw := []byte(`{
	  "strategy_id":"momentum",
	  "windows":[
	    {"window_index":1,"test_sharpe":0.2,"oos_vs_train":null,
	     "undefined_metrics":[{"metric":"oos_vs_train","reason":"train_sharpe ≈ 0 ⇒ 分母 ≈ 0"}]}
	  ],
	  "avg_test_sharpe":1.2,
	  "avg_degradation":null,
	  "undefined_metrics":[{"metric":"avg_degradation","reason":"train_sharpe ≈ 0 ⇒ 分母 ≈ 0"}]
	}`)
	var report domain.WalkForwardReport
	require.NoError(t, json.Unmarshal(raw, &report))

	summary := summarizeWalkForwardReport(&report, lockedControl(5, 2))
	require.NotNil(t, summary)

	// 0 不是真实数值，不能据此判「通过」。
	assert.False(t, summary.Passed,
		"avg_degradation 未定义时不得用 0 算出的 gap 判通过")
	assert.Contains(t, summary.Reason, "not enough defined metrics",
		"理由要显式说明指标未定义，而不是伪装成 sharpe_gap_exceeded")

	// 清单要透传给 LLM。
	require.Len(t, summary.UndefinedMetrics, 1)
	assert.Equal(t, "avg_degradation", summary.UndefinedMetrics[0].Metric)
	require.Len(t, summary.Windows, 1)
	require.Len(t, summary.Windows[0].UndefinedMetrics, 1)
	assert.Equal(t, "oos_vs_train", summary.Windows[0].UndefinedMetrics[0].Metric)
}

// ─── 泄漏控制：未锁定不得声称「样本外通过」 ─────────────────────────────

// TestSummarizeWalkForwardReport_UnlockedNeverPasses 钉住 V-27 的口径：
// 窗口指标再漂亮，只要 core 说 oos_valid=false（或锁没签/隔离带为 0/响应没有
// 自证块），L4 就必须判不通过，并且结论要写成「未锁定/不作为样本外证据」。
func TestSummarizeWalkForwardReport_UnlockedNeverPasses(t *testing.T) {
	healthy := &domain.WalkForwardReport{
		StrategyID:     "momentum",
		AvgTestSharpe:  1.2,
		AvgDegradation: 0.85, // gap = 0.15，阈值上本该通过
		OverallPass:    true,
	}
	unlockedByCore := func() *LeakageControl {
		c := lockedControl(5, 2)
		c.OOSValid = false
		c.OOSStatus = OOSStatusUnlocked
		c.Warnings = []string{"隔离带为 0：本报告不得作为样本外证据"}
		return c
	}
	validButUnlockedStatus := func() *LeakageControl {
		c := lockedControl(5, 2)
		c.OOSStatus = OOSStatusUnlocked
		return c
	}
	zeroGap := func() *LeakageControl {
		c := lockedControl(0, 0)
		return c
	}

	cases := []struct {
		name        string
		control     *LeakageControl
		wantInCause string
	}{
		{name: "core 标 oos_valid=false", control: unlockedByCore(), wantInCause: "oos_valid=false"},
		{name: "oos_status=unlocked", control: validButUnlockedStatus(), wantInCause: "oos_status"},
		{name: "隔离带 gap_days=0", control: zeroGap(), wantInCause: "gap_days=0"},
		{name: "响应没有自证块", control: nil, wantInCause: "leakage_control"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			summary := summarizeWalkForwardReport(healthy, tc.control)
			require.NotNil(t, summary)

			assert.False(t, summary.Passed, "未锁定的报告不得判 L4 通过")
			assert.Equal(t, GateReasonOOSNotLocked, summary.Reason)
			assert.Contains(t, summary.OOSConclusion, "未锁定/不作为样本外证据")
			assert.Contains(t, summary.OOSConclusion, tc.wantInCause, "结论要说明原因")
			assert.Contains(t, summary.Recommendation, "不得作为样本外证据")
			assert.NotContains(t, summary.OOSConclusion, "样本外通过",
				"不得出现「样本外通过」字样")
			// 引擎自己的 overall_pass 原样保留为信息字段，不据此改判。
			assert.True(t, summary.OverallPass)
		})
	}
}

// TestSummarizeWalkForwardReport_LockedStillPassesWhenHealthy 是对照组：
// 同样健康的指标 + 已锁定自证块 ⇒ 通过，结论写明「已锁定」。
func TestSummarizeWalkForwardReport_LockedStillPassesWhenHealthy(t *testing.T) {
	report := &domain.WalkForwardReport{
		StrategyID:     "momentum",
		AvgTestSharpe:  1.2,
		AvgDegradation: 0.85,
		OverallPass:    true,
	}
	summary := summarizeWalkForwardReport(report, lockedControl(5, 2))
	require.NotNil(t, summary)
	assert.True(t, summary.Passed)
	assert.Equal(t, GateReasonPassed, summary.Reason)
	assert.Contains(t, summary.OOSConclusion, "样本外通过")
	assert.Contains(t, summary.OOSConclusion, "已锁定")
}

// TestWalkForwardValidateTool_Execute_UnlockedReportIsNotOOSEvidence 走一遍
// 工具入口：runner 回「指标很好但未锁定」时，结果不得声称样本外通过。
func TestWalkForwardValidateTool_Execute_UnlockedReportIsNotOOSEvidence(t *testing.T) {
	control := lockedControl(5, 2)
	control.OOSValid = false
	control.OOSStatus = OOSStatusUnlocked
	control.Warnings = []string{"没有测试窗锁"}
	runner := &mockWFRunner{
		report: &domain.WalkForwardReport{
			StrategyID:     "momentum",
			AvgTestSharpe:  1.3,
			AvgDegradation: 0.9,
			OverallPass:    true,
		},
		control: control,
	}
	tt := NewWalkForwardValidateTool(runner)

	result, err := tt.Execute(context.Background(), baseWalkForwardArgs())
	require.NoError(t, err)
	summary, ok := result.(*walkForwardSummary)
	require.True(t, ok)

	assert.False(t, summary.Passed)
	assert.Equal(t, GateReasonOOSNotLocked, summary.Reason)
	assert.Contains(t, summary.OOSConclusion, "未锁定/不作为样本外证据")
	assert.Contains(t, summary.OOSConclusion, "没有测试窗锁")
	require.NotNil(t, summary.LeakageControl)
	assert.False(t, summary.LeakageControl.OOSValid)
	assert.Equal(t, OOSStatusUnlocked, summary.LeakageControl.OOSStatus)
}

// ─── Construction ───────────────────────────────────────────────────────
func TestNewWalkForwardValidateTool_NilRunnerPanics(t *testing.T) {
	assert.Panics(t, func() {
		NewWalkForwardValidateTool(nil)
	})
}

// ─── Registry integration ──────────────────────────────────────────────

func TestWalkForwardValidateTool_RegisterInRegistry(t *testing.T) {
	tt := NewWalkForwardValidateTool(&mockWFRunner{})
	reg := tools.NewRegistry()
	require.NoError(t, reg.Register(tt))

	got, err := reg.Get("walk_forward_validate")
	require.NoError(t, err)
	assert.Equal(t, "walk_forward_validate", got.Name())

	info := reg.List()
	require.Len(t, info, 1)
	assert.Equal(t, "walk_forward_validate", info[0].Name)
	assert.Len(t, info[0].Parameters, 8)
}
