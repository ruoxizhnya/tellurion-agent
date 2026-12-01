package skill

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-agent/pkg/ai/tools"
	"tellurion-agent/pkg/aistore"
)

// ─── 固定夹具 ─────────────────────────────────────────────────────────

// fakeTool 是注册表里的执行体替身：记录调用次数与最后一次入参，
// 让「拒绝发生在执行之前」可以被直接断言（计数 0 而不是只看错误文案）。
type fakeTool struct {
	name   string
	params []tools.Parameter
	result interface{}
	err    error
	calls  int
	args   map[string]interface{}
}

func (f *fakeTool) Name() string                  { return f.name }
func (f *fakeTool) Description() string           { return "fake tool: " + f.name }
func (f *fakeTool) Parameters() []tools.Parameter { return f.params }
func (f *fakeTool) OutputSchema() tools.OutputSchema {
	return tools.OutputSchema{Type: "object"}
}

func (f *fakeTool) Execute(_ context.Context, args map[string]interface{}) (interface{}, error) {
	f.calls++
	f.args = args
	if f.err != nil {
		return nil, f.err
	}
	return f.result, nil
}

// backtestParams 与 baseSpec 的「锁定 ⊕ 输入」合成结果逐条对齐：
// 注册表 schema 校验会拒绝任何未声明字段，所以夹具必须完整。
func backtestParams() []tools.Parameter {
	return []tools.Parameter{
		{Name: "commission_rate", Type: "float", Required: true},
		{Name: "slippage_rate", Type: "float", Required: true},
		{Name: "strategy_name", Type: "string", Required: true},
		{Name: "stock_pool", Type: "[]string", Required: true},
	}
}

func baseSpec() SkillSpec {
	return SkillSpec{
		Name:        "run_backtest",
		Version:     "1.0.0",
		Description: "回测技能（测试夹具）",
		Tool:        "backtest.run",
		LockedParams: map[string]interface{}{
			"commission_rate": 0.0003,
			"slippage_rate":   0.001,
		},
		Inputs: []tools.Parameter{
			{Name: "strategy_name", Type: "string", Required: true},
			{Name: "stock_pool", Type: "[]string", Required: true},
		},
		Output: tools.OutputSchema{
			Type: "object",
			Fields: []tools.OutputField{
				{Name: "total_return", Type: "float"},
				{Name: "total_trades", Type: "int"},
			},
		},
	}
}

func baseRun() SkillRun {
	return SkillRun{
		SkillName:    "run_backtest",
		SkillVersion: "1.0.0",
		RunID:        "run-1",
		Inputs: map[string]interface{}{
			"strategy_name": "momentum",
			"stock_pool":    []string{"000001.SZ"},
		},
		ModelVersion: "bt-2026.12",
		DataVersion:  "ds-2026-11-30",
	}
}

func newRegistry(t *testing.T) (*tools.Registry, *fakeTool) {
	t.Helper()
	tool := &fakeTool{
		name:   "backtest.run",
		params: backtestParams(),
		result: map[string]interface{}{
			"total_return": 0.12,
			"total_trades": 34,
		},
	}
	reg := tools.NewRegistry()
	require.NoError(t, reg.Register(tool))
	return reg, tool
}

// ─── I-V40.P1 · 契约（E-V40-2）───────────────────────────────────────

func TestSkillSpec(t *testing.T) {
	t.Run("合法声明通过", func(t *testing.T) {
		require.NoError(t, baseSpec().Validate())
	})

	t.Run("缺字段拒绝并点名", func(t *testing.T) {
		cases := []struct {
			name  string
			mut   func(*SkillSpec)
			field string
		}{
			{"缺 Name", func(s *SkillSpec) { s.Name = "  " }, "Name"},
			{"缺 Version", func(s *SkillSpec) { s.Version = "" }, "Version"},
			{"缺 Tool", func(s *SkillSpec) { s.Tool = "" }, "Tool"},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				spec := baseSpec()
				c.mut(&spec)
				err := spec.Validate()
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrInvalidSpec), "应可用 ErrInvalidSpec 分类：%v", err)
				assert.Contains(t, err.Error(), c.field)
			})
		}
	})

	t.Run("输入与锁定参数同名 ⇒ 声明不合法", func(t *testing.T) {
		spec := baseSpec()
		spec.Inputs = append(spec.Inputs, tools.Parameter{
			Name: "commission_rate", Type: "float", Required: false,
		})
		err := spec.Validate()
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrInvalidSpec))
		assert.Contains(t, err.Error(), "commission_rate")
	})

	t.Run("输入重名/空名/未知类型 ⇒ 声明不合法", func(t *testing.T) {
		spec := baseSpec()
		spec.Inputs = append(spec.Inputs, tools.Parameter{Name: "strategy_name", Type: "string"})
		require.Error(t, spec.Validate())

		spec = baseSpec()
		spec.Inputs = append(spec.Inputs, tools.Parameter{Name: " ", Type: "string"})
		require.Error(t, spec.Validate())

		spec = baseSpec()
		spec.Inputs = append(spec.Inputs, tools.Parameter{Name: "bars", Type: "object"})
		require.Error(t, spec.Validate())
	})

	t.Run("锁定参数值为 nil ⇒ 声明不合法", func(t *testing.T) {
		spec := baseSpec()
		spec.LockedParams["commission_rate"] = nil
		err := spec.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "commission_rate")
	})

	t.Run("产物 schema 必须是非空对象", func(t *testing.T) {
		spec := baseSpec()
		spec.Output = tools.OutputSchema{Type: "string"}
		require.Error(t, spec.Validate())

		spec = baseSpec()
		spec.Output = tools.OutputSchema{Type: "object"}
		require.Error(t, spec.Validate())

		spec = baseSpec()
		spec.Output.Fields = append(spec.Output.Fields, tools.OutputField{Name: "x", Type: "matrix"})
		require.Error(t, spec.Validate())

		spec = baseSpec()
		spec.Output.Fields = append(spec.Output.Fields, tools.OutputField{Name: "x", Type: "float"})
		spec.Output.Fields = append(spec.Output.Fields, tools.OutputField{Name: "x", Type: "int"})
		require.Error(t, spec.Validate())
	})

	t.Run("绑定未审计/管理级工具 ⇒ 声明不合法", func(t *testing.T) {
		spec := baseSpec()
		spec.Tool = "not_in_side_effect_table"
		err := spec.Validate()
		require.Error(t, err, "未登记工具按 fail-closed 视为 admin 级，不能作为技能执行体")
		assert.True(t, errors.Is(err, ErrInvalidSpec))
		assert.Contains(t, err.Error(), "not_in_side_effect_table")
	})

	t.Run("无锁定参数、无输入的技能也合法", func(t *testing.T) {
		spec := SkillSpec{
			Name:    "diagnose_backtest",
			Version: "1.0.0",
			Tool:    "summarize_backtest",
			Output: tools.OutputSchema{
				Type:   "object",
				Fields: []tools.OutputField{{Name: "summary", Type: "string"}},
			},
		}
		require.NoError(t, spec.Validate())
	})
}

// ─── 审计夹具 ─────────────────────────────────────────────────────────

type fakeSink struct {
	attempts int
	records  []aistore.SkillRunRecord
	err      error
}

func (f *fakeSink) RecordSkillRun(_ context.Context, rec aistore.SkillRunRecord) error {
	f.attempts++
	if f.err != nil {
		return f.err
	}
	f.records = append(f.records, rec)
	return nil
}

// ─── I-V40 · 宿主执行入口（E-V40-2）─────────────────────────────────

func TestSkillRunHost(t *testing.T) {
	t.Run("成功路径：锁定参数与输入合成后交给注册表，产物经 schema 校验", func(t *testing.T) {
		reg, tool := newRegistry(t)
		sink := &fakeSink{}
		host, err := NewHost(reg, sink)
		require.NoError(t, err)

		res, err := host.Invoke(context.Background(), baseSpec(), baseRun())
		require.NoError(t, err)

		assert.Equal(t, 1, tool.calls)
		assert.Equal(t, 0.0003, tool.args["commission_rate"], "锁定参数必须原样进入执行")
		assert.Equal(t, 0.001, tool.args["slippage_rate"])
		assert.Equal(t, "momentum", tool.args["strategy_name"])
		assert.Equal(t, 0.12, res.Output["total_return"])
		require.NotEmpty(t, res.Fingerprint, "结果必须带版本指纹")

		require.Len(t, sink.records, 1)
		rec := sink.records[0]
		assert.Equal(t, aistore.SkillOutcomeOK, rec.Outcome)
		assert.Equal(t, "backtest.run", rec.Tool)
		assert.Equal(t, "bt-2026.12", rec.ModelVersion)
		assert.Equal(t, "ds-2026-11-30", rec.DataVersion)
		assert.Equal(t, res.Fingerprint, rec.Fingerprint)
		assert.NotEmpty(t, rec.InputsDigest)
		assert.NotEmpty(t, rec.OutputDigest)
		assert.NotEqual(t, rec.InputsDigest, rec.OutputDigest)
		assert.Empty(t, rec.ErrorText)
	})

	t.Run("覆盖锁定参数 ⇒ 拒绝且工具不执行", func(t *testing.T) {
		reg, tool := newRegistry(t)
		sink := &fakeSink{}
		host, err := NewHost(reg, sink)
		require.NoError(t, err)

		run := baseRun()
		run.Inputs["commission_rate"] = 0.0
		_, err = host.Invoke(context.Background(), baseSpec(), run)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrLockedParamOverride), "应点名「覆盖锁定参数」：%v", err)
		assert.True(t, errors.Is(err, ErrInvalidRun), "也应能按「调用不合契约」大类分类：%v", err)
		assert.Contains(t, err.Error(), "commission_rate")
		assert.Equal(t, 0, tool.calls, "拒绝必须在执行之前")
		require.Len(t, sink.records, 1)
		assert.Equal(t, aistore.SkillOutcomeRejected, sink.records[0].Outcome)
		assert.Equal(t, "backtest.run", sink.records[0].Tool, "绑定工具照记：审计要看得出它想跑什么")
	})

	t.Run("未知输入 ⇒ 拒绝且工具不执行", func(t *testing.T) {
		reg, tool := newRegistry(t)
		host, err := NewHost(reg, &fakeSink{})
		require.NoError(t, err)

		run := baseRun()
		run.Inputs["start_date"] = "2024-01-01"
		_, err = host.Invoke(context.Background(), baseSpec(), run)
		require.Error(t, err)
		assert.True(t, errors.Is(err, tools.ErrInvalidArgs), "未知输入沿用入参 schema 的口径：%v", err)
		assert.Equal(t, 0, tool.calls)
	})

	t.Run("技能名/版本不匹配 ⇒ 拒绝（版本与结果绑定）", func(t *testing.T) {
		reg, tool := newRegistry(t)
		host, err := NewHost(reg, &fakeSink{})
		require.NoError(t, err)

		run := baseRun()
		run.SkillVersion = "0.9.0"
		_, err = host.Invoke(context.Background(), baseSpec(), run)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrInvalidRun))
		assert.Equal(t, 0, tool.calls)

		run = baseRun()
		run.SkillName = "other_skill"
		_, err = host.Invoke(context.Background(), baseSpec(), run)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrInvalidRun))
		assert.Equal(t, 0, tool.calls)
	})

	t.Run("缺 RunID / ModelVersion ⇒ 拒绝", func(t *testing.T) {
		reg, tool := newRegistry(t)
		host, err := NewHost(reg, &fakeSink{})
		require.NoError(t, err)

		run := baseRun()
		run.RunID = ""
		_, err = host.Invoke(context.Background(), baseSpec(), run)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrInvalidRun))

		run = baseRun()
		run.ModelVersion = " "
		_, err = host.Invoke(context.Background(), baseSpec(), run)
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrNotReproducible), "缺模型版本即不可复现：%v", err)
		assert.Equal(t, 0, tool.calls)
	})

	t.Run("工具失败 ⇒ 原样返回并记 error 审计", func(t *testing.T) {
		reg, tool := newRegistry(t)
		tool.err = errors.New("core 502")
		sink := &fakeSink{}
		host, err := NewHost(reg, sink)
		require.NoError(t, err)

		_, err = host.Invoke(context.Background(), baseSpec(), baseRun())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "core 502")
		require.Len(t, sink.records, 1)
		assert.Equal(t, aistore.SkillOutcomeError, sink.records[0].Outcome)
		assert.Contains(t, sink.records[0].ErrorText, "core 502")
		assert.NotEmpty(t, sink.records[0].Fingerprint, "失败的调用也要留下版本坐标")
	})

	t.Run("产物缺字段/类型不符/非对象 ⇒ output_invalid", func(t *testing.T) {
		cases := []struct {
			name   string
			result interface{}
		}{
			{"缺字段", map[string]interface{}{"total_return": 0.12}},
			{"类型不符", map[string]interface{}{"total_return": "0.12", "total_trades": 34}},
			{"非对象", "ok"},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				reg, tool := newRegistry(t)
				tool.result = c.result
				sink := &fakeSink{}
				host, err := NewHost(reg, sink)
				require.NoError(t, err)

				_, err = host.Invoke(context.Background(), baseSpec(), baseRun())
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrOutputSchema), "产物不合声明即失败：%v", err)
				require.Len(t, sink.records, 1)
				assert.Equal(t, aistore.SkillOutcomeOutputInvalid, sink.records[0].Outcome)
			})
		}
	})

	t.Run("拒绝路径也留证（声明不合法）", func(t *testing.T) {
		reg, tool := newRegistry(t)
		sink := &fakeSink{}
		host, err := NewHost(reg, sink)
		require.NoError(t, err)

		spec := baseSpec()
		spec.Version = ""
		_, err = host.Invoke(context.Background(), spec, baseRun())
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrInvalidSpec))
		assert.Equal(t, 0, tool.calls)
		require.Len(t, sink.records, 1)
		assert.Equal(t, aistore.SkillOutcomeSpecInvalid, sink.records[0].Outcome)
		assert.Equal(t, "run_backtest", sink.records[0].SkillName)
	})

	t.Run("审计写不进去 ⇒ 结果不算交付", func(t *testing.T) {
		reg, _ := newRegistry(t)
		sink := &fakeSink{err: errors.New("db down")}
		host, err := NewHost(reg, sink)
		require.NoError(t, err)

		res, err := host.Invoke(context.Background(), baseSpec(), baseRun())
		require.Error(t, err)
		assert.Nil(t, res, "审计失败时不得把这次结果交付出去")
		assert.True(t, errors.Is(err, ErrSkillAuditUnavailable), "错误要能点名审计面：%v", err)
		assert.Equal(t, 1, sink.attempts)
	})

	t.Run("执行不绕过注册表闸门：可执行载荷在工具前被拒", func(t *testing.T) {
		reg, tool := newRegistry(t)
		sink := &fakeSink{}
		host, err := NewHost(reg, sink)
		require.NoError(t, err)

		run := baseRun()
		run.Inputs["strategy_name"] = "momentum; drop table users"
		_, err = host.Invoke(context.Background(), baseSpec(), run)
		require.Error(t, err)
		assert.True(t, errors.Is(err, tools.ErrExecutablePayload), "技能执行必须复用注册表的载荷闸门：%v", err)
		assert.Equal(t, 0, tool.calls, "载荷命中必须在执行之前")
		require.Len(t, sink.records, 1)
		assert.Equal(t, aistore.SkillOutcomeError, sink.records[0].Outcome)
	})

	t.Run("装配期拒绝无审计面/无注册表", func(t *testing.T) {
		reg, _ := newRegistry(t)
		_, err := NewHost(reg, nil)
		require.Error(t, err)
		_, err = NewHost(nil, &fakeSink{})
		require.Error(t, err)
	})

	t.Run("outcome 枚举与 aistore 校验同集合", func(t *testing.T) {
		for _, outcome := range []string{
			aistore.SkillOutcomeOK,
			aistore.SkillOutcomeError,
			aistore.SkillOutcomeRejected,
			aistore.SkillOutcomeSpecInvalid,
			aistore.SkillOutcomeOutputInvalid,
		} {
			assert.True(t, aistore.ValidSkillOutcome(outcome), "aistore 应认这个 outcome：%s", outcome)
		}
		assert.False(t, aistore.ValidSkillOutcome("bogus"))
	})
}
