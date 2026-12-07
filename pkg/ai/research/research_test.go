package research

import (
	"errors"
	"strings"
	"testing"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	studied "github.com/ruoxizhnya/tellurion-contracts/research"
	"github.com/ruoxizhnya/tellurion-contracts/run"
)

const (
	researchHash = "1111111111111111111111111111111111111111111111111111111111111111"
	labelHash    = "4444444444444444444444444444444444444444444444444444444444444444"
)

func numScalar(t *testing.T, v float64) studied.Scalar {
	t.Helper()
	s, err := studied.NewNumberScalar(v)
	if err != nil {
		t.Fatalf("NewNumberScalar(%v): %v", v, err)
	}
	return s
}

func strScalar(t *testing.T, v string) studied.Scalar {
	t.Helper()
	s, err := studied.NewStringScalar(v)
	if err != nil {
		t.Fatalf("NewStringScalar(%q): %v", v, err)
	}
	return s
}

// fixtureUniverse 构造一份通过契约 Validate 的 UniverseSpec。
//
// content_hash 由契约自己的 canonical 算法派生后回填 —— 本仓不重算，只消费。
func fixtureUniverse(t *testing.T) *studied.UniverseSpec {
	t.Helper()
	u := studied.UniverseSpec{
		UniverseID:          "u-csi300-50",
		Version:             studied.VersionV1,
		MembershipRule:      studied.MembershipExplicitSymbols,
		EffectiveStart:      "2025-01-02",
		EffectiveEnd:        "2026-11-13",
		Symbols:             []string{"000001.SZ", "600000.SH"},
		ListingAgeRule:      "at least 120 trading days before a fold starts",
		SuspensionRule:      "use last tradable close; never forward-fill a suspended bar",
		STRule:              "exclude ST names at the fold start",
		LiquidityRule:       "20-day median turnover >= 10m CNY",
		PriceRule:           "exclude limit-up/limit-down fills",
		DelistingRule:       "force exit on the last tradable day",
		CorporateActionRule: "adjust prices with the core corporate-action ledger",
		Members: []studied.UniverseMember{
			{Symbol: "000001.SZ", InclusionReason: "survivor", SourceRef: "fixture:e-v44-2#000001.SZ", ListedOn: "1991-04-03"},
			{Symbol: "600000.SH", InclusionReason: "survivor", SourceRef: "fixture:e-v44-2#600000.SH", ListedOn: "1999-11-10"},
		},
		PITAssertion:        studied.PITNotAsserted,
		RegistrationMode:    studied.RegistrationRetrospectiveReplay,
		EvidenceEligibility: studied.EvidenceResearchOnly,
	}
	h, err := u.Hash()
	if err != nil {
		t.Fatalf("universe Hash: %v", err)
	}
	u.ContentHash = h
	if err := u.Validate(); err != nil {
		t.Fatalf("fixture universe 必须通过契约 Validate: %v", err)
	}
	return &u
}

func fixtureProtocol(t *testing.T, u *studied.UniverseSpec) *studied.ResearchProtocol {
	t.Helper()
	dataVersion := "2026-11-13"
	baseline := "legacy-e-v44-2/v1"
	p := studied.ResearchProtocol{
		ProtocolID: "rp-momentum",
		Version:    studied.VersionV1,
		ResearchRef: studied.SpecRef{
			ID: "e-v44-2-momentum", Version: studied.VersionV1, ContentHash: researchHash,
		},
		SnapshotRef: studied.SnapshotRef{
			DatasetIdentity: "tellurion-data:bars:ashare",
			DataVersion:     &dataVersion,
			Source:          "tellurion-data:fixture:e-v44-2@2026-11-13",
		},
		UniverseRef: studied.SpecRef{ID: u.UniverseID, Version: u.Version, ContentHash: u.ContentHash},
		LabelRef:    studied.SpecRef{ID: "wfa-eval-v1", Version: studied.VersionV1, ContentHash: labelHash},
		BaselineRef: &baseline,
		BaseRunSpec: studied.BaseRunSpec{
			Strategy: "momentum",
			StrategyParams: map[string]studied.Scalar{
				"lookback_days": numScalar(t, 10),
				"top_n":         numScalar(t, 5),
			},
			StartDate:      "2025-01-02",
			EndDate:        "2026-11-13",
			InitialCapital: 1_000_000,
			CommissionRate: 0.0003,
			SlippageRate:   0.001,
			FillTiming:     contracts.FillTimingNextOpen,
			Seed:           7,
		},
		WFAPlan:      studied.WFAPlan{TrainDays: 90, TestDays: 90, StepDays: 90, MinTrainDays: 90},
		PurgeEmbargo: run.PurgeEmbargoSpec{PurgeDays: 2, EmbargoDays: 2},
		ParameterSpace: map[string]studied.Scalar{
			"lookback_days": numScalar(t, 10),
			"top_n":         numScalar(t, 5),
		},
		TrialBudget:               studied.TrialBudget{MaxTrials: 3, CountingRule: studied.CountingRuleAttempts},
		PrimaryMetric:             string(studied.MetricOverallPass),
		SecondaryMetrics:          []string{"avg_test_return", "avg_test_sharpe"},
		RiskConstraints:           "max 2% daily loss; no leverage",
		CostModelRef:              "core.fees.ashare/v1",
		ExecutionAssumptions:      "next_open fills with 0.1% slippage",
		RandomSeeds:               []int64{7, 11},
		StoppingRules:             []string{"trial_budget_exhausted"},
		PassFailInconclusiveRules: "passed only when locked+valid+nonzero OOS fills+overall_pass",
		RegistrationMode:          studied.RegistrationRetrospectiveReplay,
		EvidenceEligibility:       studied.EvidenceResearchOnly,
		FrozenAt:                  "2026-12-06T15:30:00Z",
	}
	hash, err := p.Hash()
	if err != nil {
		t.Fatalf("protocol Hash: %v", err)
	}
	p.ContentHash = hash
	if err := p.Validate(); err != nil {
		t.Fatalf("fixture protocol 必须通过契约 Validate: %v", err)
	}
	return &p
}

func TestBuildPlanUsesFrozenValues(t *testing.T) {
	u := fixtureUniverse(t)
	plan, err := BuildPlan(fixtureProtocol(t, u), u)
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
	if len(plan.Symbols) != 2 || plan.Symbols[0] != "000001.SZ" {
		t.Errorf("票池未取自 universe: %v", plan.Symbols)
	}
}

func TestBuildPlanRejectsMismatchedUniverse(t *testing.T) {
	u := fixtureUniverse(t)
	p := fixtureProtocol(t, u)
	// 先改 ref 再重算协议 hash，避免契约先判「协议自身 hash 不符」。
	p.UniverseRef.ContentHash = researchHash
	hash, err := p.Hash()
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	p.ContentHash = hash
	if err := p.Validate(); err != nil {
		t.Fatalf("改 ref 后协议形状仍合法: %v", err)
	}
	if _, err := BuildPlan(p, u); !errors.Is(err, ErrProtocolInvalid) {
		t.Fatalf("universe hash 不一致必须拒绝，got %v", err)
	}
}

func TestBuildPlanRejectsMissingLookback(t *testing.T) {
	u := fixtureUniverse(t)
	p := fixtureProtocol(t, u)
	// 移除 lookback_days 后重算 hash，否则契约先判 hash 不符（不是本用例要测的点）。
	p.ParameterSpace = map[string]studied.Scalar{"top_n": numScalar(t, 5)}
	hash, err := p.Hash()
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	p.ContentHash = hash
	if err := p.Validate(); err != nil {
		t.Fatalf("改参后仍应形状合法: %v", err)
	}
	if _, err := BuildPlan(p, u); !errors.Is(err, ErrProtocolInvalid) {
		t.Fatalf("缺 lookback_days 必须拒绝，got %v", err)
	}
}

func TestCheckOverrides(t *testing.T) {
	u := fixtureUniverse(t)
	plan, err := BuildPlan(fixtureProtocol(t, u), u)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}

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

	if err := plan.CheckOverrides(Overrides{MaxTries: 4}); !errors.Is(err, ErrTrialBudgetExhausted) {
		t.Fatalf("超预算必须判 ErrTrialBudgetExhausted，got %v", err)
	}
	if got := plan.Tries(0, 20); got != 3 {
		t.Errorf("默认尝试数应按预算截断到 3，got %d", got)
	}
	if got := plan.Tries(2, 20); got != 2 {
		t.Errorf("请求 2 应原样，got %d", got)
	}
}

func TestPlanContextIsContractShape(t *testing.T) {
	u := fixtureUniverse(t)
	plan, err := BuildPlan(fixtureProtocol(t, u), u)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	trialID := "33333333333333333333333333333333"
	rc := plan.Context(trialID)
	if err := rc.Validate(); err != nil {
		t.Fatalf("契约坐标必须合法: %v", err)
	}
	if rc.RegistrationMode != studied.RegistrationRetrospectiveReplay ||
		rc.EvidenceEligibility != studied.EvidenceResearchOnly {
		t.Errorf("坐标口径不对: %+v", rc)
	}
	if rc.ProtocolRef.ContentHash != plan.Protocol.ContentHash || rc.TrialID != trialID {
		t.Errorf("坐标未带协议/trial: %+v", rc)
	}

	// 空 trial 必须被契约拒绝（不得用空串补齐）。
	rc.TrialID = ""
	if err := rc.Validate(); err == nil {
		t.Fatal("缺 trial_id 必须拒绝")
	}
}

func TestValidateProtocolRef(t *testing.T) {
	u := fixtureUniverse(t)
	p := fixtureProtocol(t, u)
	ref := studied.ProtocolRef{ProtocolID: p.ProtocolID, Version: p.Version, ContentHash: p.ContentHash}
	if err := ValidateProtocolRef(p, ref); err != nil {
		t.Fatalf("一致 ref 不应报错: %v", err)
	}

	bad := ref
	bad.ContentHash = strings.Repeat("9", 64)
	if err := ValidateProtocolRef(p, bad); !errors.Is(err, ErrProtocolInvalid) {
		t.Fatalf("hash 不一致必须拒绝，got %v", err)
	}
	other := ref
	other.ProtocolID = "other"
	if err := ValidateProtocolRef(p, other); !errors.Is(err, ErrProtocolInvalid) {
		t.Fatalf("id 不一致必须拒绝，got %v", err)
	}
}

func TestLegacyUnfrozenIsAgentLabel(t *testing.T) {
	if LegacyUnfrozen != "legacy_unfrozen" {
		t.Errorf("legacy 标签被改成了 %q：读面口径变了", LegacyUnfrozen)
	}
	// 契约没有 legacy 一态 —— 零值坐标必须非法，所以 legacy 轮次不写 research_context。
	var zero studied.ResearchContext
	if err := zero.Validate(); err == nil {
		t.Fatal("契约零值坐标必须非法（legacy 轮次因此不写 research_context）")
	}
}
