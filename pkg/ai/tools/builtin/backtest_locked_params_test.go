package builtin

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"tellurion-agent/pkg/ai/skill"
	"tellurion-agent/pkg/ai/tools"
	"tellurion-agent/pkg/aistore"
)

// ─── 只实现 contracts.BacktestRunner 的执行体（不能携带锁）─────────────

type plainRunner struct {
	calls int
}

func (p *plainRunner) RunBacktest(_ context.Context, _ string, _ []string, _, _ string) (*domain.BacktestResult, error) {
	p.calls++
	return &domain.BacktestResult{TotalTrades: 1}, nil
}

// ─── 工具层：锁必须由调用参数给足，工具不代填 ─────────────────────────

func TestBacktestTool_LockedParamKeys(t *testing.T) {
	tt := NewBacktestTool(&mockRunner{})
	keys := tt.LockedParamKeys()
	assert.Equal(t, []string{"fill_timing", "slippage_rate", "commission_rate"}, keys)

	// 返回副本：调用方改它不能污染工具的声明。
	keys[0] = "hacked"
	assert.Equal(t, "fill_timing", tt.LockedParamKeys()[0])
}

func TestBacktestTool_RejectsWithoutLockedParams(t *testing.T) {
	cases := []struct {
		name  string
		mut   func(map[string]interface{})
		field string
	}{
		{"缺 fill_timing", func(a map[string]interface{}) { delete(a, "fill_timing") }, "fill_timing"},
		{"缺 slippage_rate", func(a map[string]interface{}) { delete(a, "slippage_rate") }, "slippage_rate"},
		{"缺 commission_rate", func(a map[string]interface{}) { delete(a, "commission_rate") }, "commission_rate"},
		{"成交口径不在枚举内", func(a map[string]interface{}) { a["fill_timing"] = "voodoo" }, "fill_timing"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			runner := &mockRunner{}
			tt := NewBacktestTool(runner)

			args := map[string]interface{}{
				"strategy_name":   "momentum",
				"stock_pool":      []string{"000001.SZ"},
				"start_date":      "2022-01-01",
				"end_date":        "2024-01-01",
				"fill_timing":     "next_open",
				"slippage_rate":   0.001,
				"commission_rate": 0.0003,
			}
			c.mut(args)

			_, err := tt.Execute(context.Background(), args)
			require.Error(t, err)
			assert.True(t, errors.Is(err, tools.ErrInvalidArgs), "锁缺失/非法是入参问题：%v", err)
			assert.Contains(t, err.Error(), c.field)
			assert.Equal(t, 0, runner.calls, "没锁就不能进入执行体（更不能出网）")
			assert.Equal(t, 0, runner.lockedCalls)
		})
	}
}

func TestBacktestTool_RejectsRunnerWithoutLockSupport(t *testing.T) {
	runner := &plainRunner{}
	tt := NewBacktestTool(runner)

	_, err := tt.Execute(context.Background(), map[string]interface{}{
		"strategy_name":   "momentum",
		"stock_pool":      []string{"000001.SZ"},
		"start_date":      "2022-01-01",
		"end_date":        "2024-01-01",
		"fill_timing":     "next_open",
		"slippage_rate":   0.001,
		"commission_rate": 0.0003,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "不接受 locked_params", "不支持锁的执行体必须 fail-closed，不能悄悄发出无锁请求")
	assert.Equal(t, 0, runner.calls)
}

// ─── 端到端：SkillSpec.LockedParams 是锁值的唯一来源 ──────────────────

type recordingSink struct {
	records []aistore.SkillRunRecord
}

func (s *recordingSink) RecordSkillRun(_ context.Context, record aistore.SkillRunRecord) error {
	s.records = append(s.records, record)
	return nil
}

func runBacktestSpec(withLocks bool) skill.SkillSpec {
	spec := skill.SkillSpec{
		Name:    "run_backtest",
		Version: "1.0.0",
		Tool:    "backtest.run",
		Inputs: []tools.Parameter{
			{Name: "strategy_name", Type: "string", Required: true},
			{Name: "stock_pool", Type: "[]string", Required: true},
			{Name: "start_date", Type: "string", Required: true},
			{Name: "end_date", Type: "string", Required: true},
		},
		Output: tools.OutputSchema{
			Type:   "object",
			Fields: []tools.OutputField{{Name: "total_trades", Type: "int"}},
		},
		LockedParams: map[string]interface{}{},
	}
	if withLocks {
		spec.LockedParams = map[string]interface{}{
			"fill_timing":     "next_open",
			"slippage_rate":   0.001,
			"commission_rate": 0.0003,
		}
	}
	return spec
}

func runBacktestRun() skill.SkillRun {
	return skill.SkillRun{
		SkillName:    "run_backtest",
		SkillVersion: "1.0.0",
		RunID:        "run-1",
		Inputs: map[string]interface{}{
			"strategy_name": "momentum",
			"stock_pool":    []string{"000001.SZ"},
			"start_date":    "2022-01-01",
			"end_date":      "2024-01-01",
		},
		ModelVersion: "bt-2026.12",
	}
}

// TestBacktestSkill_LockedParamsFlow 是 V-40.P2 在 agent 侧的第一条真实用途：
// 锁值只来自 SkillSpec.LockedParams，经宿主合成入参、由工具组装成 wire 块，
// 执行体收到的就是声明值 —— 中间没有任何一层补默认值。
func TestBacktestSkill_LockedParamsFlow(t *testing.T) {
	runner := &mockRunner{}
	tool := NewBacktestTool(runner)
	reg := tools.NewRegistry()
	require.NoError(t, reg.Register(tool))

	sink := &recordingSink{}
	host, err := skill.NewHost(reg, sink)
	require.NoError(t, err)

	result, err := host.Invoke(context.Background(), runBacktestSpec(true), runBacktestRun())
	require.NoError(t, err)
	require.NotNil(t, result)

	require.Equal(t, 1, runner.lockedCalls)
	assert.Equal(t, "next_open", runner.lastLocked.FillTiming)
	assert.InDelta(t, 0.001, runner.lastLocked.SlippageRate, 1e-12)
	assert.InDelta(t, 0.0003, runner.lastLocked.CommissionRate, 1e-12)

	require.Len(t, sink.records, 1)
	assert.Equal(t, aistore.SkillOutcomeOK, sink.records[0].Outcome)
	assert.Equal(t, "backtest.run", sink.records[0].Tool)
}

// TestBacktestSkill_UnlockedSpecIsRefusedBeforeRequest 对应要求 3：
// 技能没声明锁定参数时，在发请求之前就拒（执行体一次也不调，审计落 spec_invalid）。
func TestBacktestSkill_UnlockedSpecIsRefusedBeforeRequest(t *testing.T) {
	runner := &mockRunner{}
	tool := NewBacktestTool(runner)
	reg := tools.NewRegistry()
	require.NoError(t, reg.Register(tool))

	sink := &recordingSink{}
	host, err := skill.NewHost(reg, sink)
	require.NoError(t, err)

	_, err = host.Invoke(context.Background(), runBacktestSpec(false), runBacktestRun())
	require.Error(t, err)
	assert.True(t, errors.Is(err, skill.ErrSkillUnlocked), "应点名「技能未声明锁定参数」：%v", err)
	assert.Contains(t, err.Error(), "fill_timing")
	assert.Equal(t, 0, runner.calls, "未锁定的调用不得进入执行体")
	assert.Equal(t, 0, runner.lockedCalls)

	require.Len(t, sink.records, 1)
	assert.Equal(t, aistore.SkillOutcomeSpecInvalid, sink.records[0].Outcome)
	assert.Contains(t, sink.records[0].ErrorText, "fill_timing")
}
