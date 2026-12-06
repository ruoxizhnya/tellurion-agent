package research

import (
	"errors"
	"strings"
	"testing"
)

const (
	h1 = "1111111111111111111111111111111111111111111111111111111111111111"
	h2 = "2222222222222222222222222222222222222222222222222222222222222222"
)

func goodProtocol() *Protocol {
	capital := 1_000_000.0
	commission := 0.0003
	slippage := 0.001
	seed := int64(42)
	return &Protocol{
		ProtocolID:          "rp-momentum",
		Version:             "v1",
		ContentHash:         h1,
		RegistrationMode:    RegistrationRetrospectiveReplay,
		EvidenceEligibility: EligibilityResearchOnly,
		UniverseRef: ProtocolRef{
			ProtocolID: "u-csi300-50", Version: "v1", ContentHash: h2,
		},
		BaseRunSpec: BaseRunSpec{
			Strategy: "momentum",
			StrategyParams: map[string]any{
				"lookback_days": float64(10), "top_n": float64(5),
			},
			StartDate: "2025-01-02", EndDate: "2026-11-13",
			InitialCapital: &capital, CommissionRate: &commission, SlippageRate: &slippage,
			FillTiming: "next_open", Seed: &seed,
		},
		WFAPlan:        WFAPlan{TrainDays: 90, TestDays: 90, StepDays: 90, MinTrainDays: 30},
		PurgeEmbargo:   PurgeEmbargo{PurgeDays: 2, EmbargoDays: 2},
		ParameterSpace: map[string]any{"lookback_days": float64(10)},
		TrialBudget:    TrialBudget{MaxTrials: 3, CountingRule: CountingRuleAttempts},
	}
}

func goodUniverse() *Universe {
	return &Universe{
		UniverseID: "u-csi300-50", Version: "v1", ContentHash: h2,
		Symbols: []string{"000001.SZ", "600000.SH"},
	}
}

func TestProtocolRefValidate(t *testing.T) {
	good := ProtocolRef{ProtocolID: "rp", Version: "v1", ContentHash: h1}
	if err := good.Validate(); err != nil {
		t.Fatalf("合法 ref 不应报错: %v", err)
	}
	for name, ref := range map[string]ProtocolRef{
		"缺 id":       {Version: "v1", ContentHash: h1},
		"缺版本":        {ProtocolID: "rp", ContentHash: h1},
		"缺 hash":     {ProtocolID: "rp", Version: "v1"},
		"hash 非 hex": {ProtocolID: "rp", Version: "v1", ContentHash: "zzz"},
		"hash 大写":    {ProtocolID: "rp", Version: "v1", ContentHash: strings.Repeat("A", 64)},
	} {
		t.Run(name, func(t *testing.T) {
			err := ref.Validate()
			if !errors.Is(err, ErrProtocolInvalid) {
				t.Fatalf("必须判 ErrProtocolInvalid，got %v", err)
			}
		})
	}
}

func TestProtocolValidateRejectsOutOfScope(t *testing.T) {
	cases := map[string]func(*Protocol){
		"非 M0 注册模式":           func(p *Protocol) { p.RegistrationMode = "frozen" },
		"缺 hash":              func(p *Protocol) { p.ContentHash = "" },
		"非 v1":                func(p *Protocol) { p.Version = "v2" },
		"预算为 0":               func(p *Protocol) { p.TrialBudget.MaxTrials = 0 },
		"计数规则非 attempts":      func(p *Protocol) { p.TrialBudget.CountingRule = "trials" },
		"日期缺失":                func(p *Protocol) { p.BaseRunSpec.StartDate = "" },
		"结束早于开始":              func(p *Protocol) { p.BaseRunSpec.EndDate = "2024-01-01" },
		"缺初始资金":               func(p *Protocol) { p.BaseRunSpec.InitialCapital = nil },
		"缺佣金":                 func(p *Protocol) { p.BaseRunSpec.CommissionRate = nil },
		"缺滑点":                 func(p *Protocol) { p.BaseRunSpec.SlippageRate = nil },
		"缺成交时点":               func(p *Protocol) { p.BaseRunSpec.FillTiming = "" },
		"缺 seed":              func(p *Protocol) { p.BaseRunSpec.Seed = nil },
		"窗口零值":                func(p *Protocol) { p.WFAPlan.MinTrainDays = 0 },
		"隔离带合计 0":             func(p *Protocol) { p.PurgeEmbargo = PurgeEmbargo{} },
		"参数空间非标量":             func(p *Protocol) { p.ParameterSpace = map[string]any{"lookback_days": []any{1}} },
		"参数空间为空":              func(p *Protocol) { p.ParameterSpace = map[string]any{} },
		"universe ref 缺 hash": func(p *Protocol) { p.UniverseRef.ContentHash = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			p := goodProtocol()
			mutate(p)
			if err := p.Validate(); !errors.Is(err, ErrProtocolInvalid) {
				t.Fatalf("必须判 ErrProtocolInvalid，got %v", err)
			}
		})
	}
}

func TestProtocolValidateRef(t *testing.T) {
	p := goodProtocol()
	if err := p.ValidateRef(*p.ProtocolRefForTest()); err != nil {
		t.Fatalf("一致 ref 不应报错: %v", err)
	}
	bad := ProtocolRef{ProtocolID: "rp-momentum", Version: "v1", ContentHash: h1[:63] + "3"}
	if err := p.ValidateRef(bad); !errors.Is(err, ErrProtocolInvalid) {
		t.Fatalf("hash 不一致必须拒绝，got %v", err)
	}
	if err := p.ValidateRef(ProtocolRef{ProtocolID: "other", Version: "v1", ContentHash: h1}); !errors.Is(err, ErrProtocolInvalid) {
		t.Fatalf("id 不一致必须拒绝，got %v", err)
	}
}

// ProtocolRefForTest 是测试里取协议坐标的小工具（生产由 Plan.ProtocolRef 提供）。
func (p *Protocol) ProtocolRefForTest() *ProtocolRef {
	return &ProtocolRef{ProtocolID: p.ProtocolID, Version: p.Version, ContentHash: p.ContentHash}
}

func TestBuildPlan(t *testing.T) {
	plan, err := BuildPlan(goodProtocol(), goodUniverse())
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	if plan.StartDate != "2025-01-02" || plan.EndDate != "2026-11-13" {
		t.Errorf("冻结日期不对: %s..%s", plan.StartDate, plan.EndDate)
	}
	if plan.LookbackDays != 10 || plan.MaxTrials != 3 {
		t.Errorf("冻结窗口/预算不对: lookback=%d max=%d", plan.LookbackDays, plan.MaxTrials)
	}
	if plan.WFAPlan.TrainDays != 90 || plan.PurgeEmbargo.Gap() != 4 {
		t.Errorf("冻结窗口计划/隔离带不对: wfa=%+v purge=%+v", plan.WFAPlan, plan.PurgeEmbargo)
	}
	if len(plan.Symbols) != 2 {
		t.Errorf("票池未取自 universe: %v", plan.Symbols)
	}

	// parameter_space 缺 lookback_days ⇒ 不补默认，直接拒绝。
	p := goodProtocol()
	p.ParameterSpace = map[string]any{}
	if _, err := BuildPlan(p, goodUniverse()); !errors.Is(err, ErrProtocolInvalid) {
		t.Fatalf("缺冻结 lookback 必须拒绝，got %v", err)
	}

	// universe hash 不一致 ⇒ 拒绝。
	u := goodUniverse()
	u.ContentHash = h1
	if _, err := BuildPlan(goodProtocol(), u); !errors.Is(err, ErrProtocolInvalid) {
		t.Fatalf("universe hash 不一致必须拒绝，got %v", err)
	}
}

func TestPlanCheckOverrides(t *testing.T) {
	plan, err := BuildPlan(goodProtocol(), goodUniverse())
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}

	// 与冻结值一致不算覆盖（含票池集合比较，顺序无关）。
	ok := Overrides{
		StartDate: plan.StartDate, EndDate: plan.EndDate,
		StockPool:   []string{"600000.SH", "000001.SZ"},
		LookbackMin: 10, LookbackMax: 10,
		MaxTries: 2,
	}
	if err := plan.CheckOverrides(ok); err != nil {
		t.Fatalf("与冻结值一致不应报错: %v", err)
	}

	cases := []struct {
		name  string
		req   Overrides
		field string
	}{
		{"日期覆盖", Overrides{StartDate: "2024-01-01"}, "start_date"},
		{"结束日期覆盖", Overrides{EndDate: "2027-01-01"}, "end_date"},
		{"票池多一只", Overrides{StockPool: []string{"000001.SZ", "600000.SH", "300750.SZ"}}, "stock_pool"},
		{"票池换一只", Overrides{StockPool: []string{"000001.SZ", "300750.SZ"}}, "stock_pool"},
		{"lookback_min 覆盖", Overrides{LookbackMin: 5}, "lookback_min"},
		{"lookback_max 覆盖", Overrides{LookbackMax: 250}, "lookback_max"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := plan.CheckOverrides(tc.req)
			if !errors.Is(err, ErrFrozenOverride) {
				t.Fatalf("必须判 ErrFrozenOverride，got %v", err)
			}
			var oe *OverrideError
			if !errors.As(err, &oe) || oe.Field != tc.field {
				t.Errorf("必须点名字段 %q，got %v", tc.field, err)
			}
		})
	}

	// 超预算不是「覆盖」，而是 409 trial_budget_exhausted。
	if err := plan.CheckOverrides(Overrides{MaxTries: 4}); !errors.Is(err, ErrTrialBudgetExhausted) {
		t.Fatalf("超预算必须判 ErrTrialBudgetExhausted，got %v", err)
	}
	// 未提供取默认，并按预算截断。
	if got := plan.Tries(0, 20); got != 3 {
		t.Errorf("默认尝试数应按预算截断到 3，got %d", got)
	}
	if got := plan.Tries(2, 20); got != 2 {
		t.Errorf("请求 2 应原样，got %d", got)
	}
}

func TestContextSemantics(t *testing.T) {
	legacy := LegacyContext()
	if err := legacy.Validate(); err != nil {
		t.Fatalf("legacy 坐标应合法: %v", err)
	}
	if legacy.RegistrationMode != RegistrationLegacyUnfrozen || legacy.ProtocolRef != nil || legacy.TrialID != nil {
		t.Errorf("legacy 坐标必须标 legacy_unfrozen 且不带协议/trial: %+v", legacy)
	}
	// legacy 伪装 frozen/retrospective ⇒ 拒绝。
	bogus := legacy
	bogus.RegistrationMode = RegistrationRetrospectiveReplay
	if err := bogus.Validate(); !errors.Is(err, ErrProtocolInvalid) {
		t.Fatalf("legacy 不得伪装 retrospective_replay，got %v", err)
	}

	plan, err := BuildPlan(goodProtocol(), goodUniverse())
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	frozen := plan.Context("33333333333333333333333333333333")
	if err := frozen.Validate(); err != nil {
		t.Fatalf("frozen 坐标应合法: %v", err)
	}
	if frozen.RegistrationMode != RegistrationRetrospectiveReplay || frozen.EvidenceEligibility != EligibilityResearchOnly {
		t.Errorf("frozen 坐标口径不对: %+v", frozen)
	}
	if frozen.ProtocolRef == nil || frozen.ProtocolRef.ContentHash != h1 {
		t.Errorf("frozen 坐标必须带协议 ref: %+v", frozen)
	}

	// 缺 trial_id 的 frozen 坐标 ⇒ 拒绝（不得用空串补齐）。
	noTrial := frozen
	noTrial.TrialID = nil
	if err := noTrial.Validate(); !errors.Is(err, ErrProtocolInvalid) {
		t.Fatalf("缺 trial_id 必须拒绝，got %v", err)
	}
}
