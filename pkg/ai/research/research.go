// Package research 承载 V3.0 M0-01 的「协议化研究」最小消费形状。
//
// 契约真相在 `tellurion-contracts` 的（尚未发版的）`research` 包与
// `tellurion-docs:docs/design/v3-0-m0-implementation-design.md`；本包只是
// **agent 侧消费点**需要的字段子集 + 校验，不复制四对象的完整定义，也不
// 重算 canonical/hash —— hash 由 owner 仓算好，这里只做「缺失 / 不匹配即拒绝」。
//
// 重开条件：contracts 发布 `research` 包（设计 §8 预计 v0.25.0）后，本包的
// `ProtocolRef` / `ResearchContext` 改成对 contracts 类型的别名或直接引用，
// 并删掉这里的重复声明；在那之前不引入 `replace` / 伪版本。
package research

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// 冻结词表（设计 §1.3 / §2）。M0 只允许这两个注册模式与一种证据资格。
const (
	RegistrationRetrospectiveReplay = "retrospective_replay"
	// RegistrationLegacyUnfrozen 是「没有 protocol_ref 的旧请求」的标记：
	// 保持既有行为，但不可晋级。它不是预注册，也不是 frozen。
	RegistrationLegacyUnfrozen = "legacy_unfrozen"

	EligibilityResearchOnly = "research_only"
)

// ErrProtocolInvalid 是协议/宇宙读回后形状不合法的哨兵：缺 hash、枚举越界、
// 预算非正、冻结值缺失都在这一类。判据用 errors.Is，不去比文案。
var ErrProtocolInvalid = errors.New("research protocol invalid")

// ProtocolRef 是协议的唯一坐标（{id, version, content_hash} 三元组）。
//
// 三个字段缺一即拒绝：设计 §1.3 的硬不变量 5 —— 不得用「最新版本」或空串补齐。
type ProtocolRef struct {
	ProtocolID  string `json:"protocol_id"`
	Version     string `json:"version"`
	ContentHash string `json:"content_hash"`
}

// Validate 检查三元组完整且 hash 是 64 位小写 hex。
func (r ProtocolRef) Validate() error {
	if strings.TrimSpace(r.ProtocolID) == "" {
		return fmt.Errorf("%w: protocol_ref.protocol_id 为空（不得用「最新版本」隐式解析）", ErrProtocolInvalid)
	}
	if strings.TrimSpace(r.Version) == "" {
		return fmt.Errorf("%w: protocol_ref.version 为空（引用必须带版本）", ErrProtocolInvalid)
	}
	if !isLowerHex(r.ContentHash, 64) {
		return fmt.Errorf("%w: protocol_ref.content_hash 必须是 64 位小写 hex，实际 %q", ErrProtocolInvalid, r.ContentHash)
	}
	return nil
}

// Context 是写进每次 experiment `params.research_context` 的坐标（设计 §2.5 / §7.4）。
//
// 只承载坐标，不承载结论、订单或审批。没有 protocol_ref 的旧请求写
// registration_mode=legacy_unfrozen；有协议时写 retrospective_replay/research_only。
// 可空字段按设计 §3.2 规则 7 写 `null` 而不是省略（legacy 的 trial_id 为 null）。
type Context struct {
	ProtocolRef         *ProtocolRef `json:"protocol_ref"`
	TrialID             *string      `json:"trial_id"`
	RegistrationMode    string       `json:"registration_mode"`
	EvidenceEligibility string       `json:"evidence_eligibility"`
}

// LegacyContext 是「没有 protocol_ref」的旧请求坐标：保持现有行为，但明确
// 标成 legacy/unfrozen，避免被读成已冻结或预注册。
func LegacyContext() Context {
	return Context{
		ProtocolRef:         nil,
		TrialID:             nil,
		RegistrationMode:    RegistrationLegacyUnfrozen,
		EvidenceEligibility: EligibilityResearchOnly,
	}
}

// FrozenContext 是带协议坐标的一次尝试：ref 必须与已登记协议一致，
// trial_id 由 orchestration 的 replay 受理后返回。
func FrozenContext(ref ProtocolRef, trialID string, registrationMode string, eligibility string) Context {
	return Context{
		ProtocolRef:         &ref,
		TrialID:             &trialID,
		RegistrationMode:    registrationMode,
		EvidenceEligibility: eligibility,
	}
}

// Validate 检查坐标没有自相矛盾：legacy 不得带 protocol_ref；frozen 必须带全三元组与 trial。
func (c Context) Validate() error {
	switch c.RegistrationMode {
	case RegistrationLegacyUnfrozen:
		if c.ProtocolRef != nil {
			return fmt.Errorf("%w: legacy/unfrozen 不得携带 protocol_ref", ErrProtocolInvalid)
		}
		if c.TrialID != nil {
			return fmt.Errorf("%w: legacy/unfrozen 不得携带 trial_id", ErrProtocolInvalid)
		}
	case RegistrationRetrospectiveReplay:
		if c.ProtocolRef == nil {
			return fmt.Errorf("%w: retrospective_replay 必须携带 protocol_ref", ErrProtocolInvalid)
		}
		if err := c.ProtocolRef.Validate(); err != nil {
			return err
		}
		if c.TrialID == nil || strings.TrimSpace(*c.TrialID) == "" {
			return fmt.Errorf("%w: retrospective_replay 必须携带 orchestration 返回的 trial_id", ErrProtocolInvalid)
		}
		if !isLowerHex(*c.TrialID, 32) {
			return fmt.Errorf("%w: trial_id 必须是 32 位小写 hex，实际 %q", ErrProtocolInvalid, *c.TrialID)
		}
	default:
		return fmt.Errorf("%w: 未知 registration_mode %q", ErrProtocolInvalid, c.RegistrationMode)
	}
	if c.EvidenceEligibility != EligibilityResearchOnly {
		return fmt.Errorf("%w: M0 只允许 evidence_eligibility=%q，实际 %q",
			ErrProtocolInvalid, EligibilityResearchOnly, c.EvidenceEligibility)
	}
	return nil
}

// BaseRunSpec 是协议冻结的请求侧字段（设计 §2.4 新版）：重放唯一来源。
//
// 指针字段表示「契约要求存在」而不是「值可为 0」：`commission_rate=0`
// 是合法声明（零佣金），但**缺键**不是 —— 缺键意味着协议没冻结该口径。
type BaseRunSpec struct {
	Strategy       string         `json:"strategy"`
	StrategyParams map[string]any `json:"strategy_params"`
	StartDate      string         `json:"start_date"`
	EndDate        string         `json:"end_date"`
	InitialCapital *float64       `json:"initial_capital"`
	CommissionRate *float64       `json:"commission_rate"`
	SlippageRate   *float64       `json:"slippage_rate"`
	FillTiming     string         `json:"fill_timing"`
	Seed           *int64         `json:"seed"`
}

// WFAPlan 是冻结的窗口计划（设计 §2.4）：四个**正整数、全部必填**。
//
// 刻意不复用 `domain.WalkForwardParams` 的 `*int` 请求形态 —— 那是「未提供
// 就交给 core 默认 250/60/60」的三态；协议冻结的是生效值，nil 会让 core
// 悄悄回落默认，正是本单要挡住的东西。
type WFAPlan struct {
	TrainDays    int `json:"train_days"`
	TestDays     int `json:"test_days"`
	StepDays     int `json:"step_days"`
	MinTrainDays int `json:"min_train_days"`
}

// TrialBudget 是协议预注册的 trial 上限（设计 §2.4 / §5）。
//
// `max_trials` 计入 **attempt/提交次数**（含失败与重试），不是 `trial_id`
// 去重数；`counting_rule` 在 M0 固定为 `attempts`。
type TrialBudget struct {
	MaxTrials    int    `json:"max_trials"`
	CountingRule string `json:"counting_rule"`
}

// CountingRuleAttempts 是 M0 唯一允许的计数规则（设计 §5.2）。
const CountingRuleAttempts = "attempts"

// Protocol 是 orchestration `GET /api/research/protocols/{id}/{version}` 的
// **消费侧读形状**：只声明 agent 校验要用的字段，其余字段解码时忽略。
//
// 不做 DisallowUnknownFields：那是提交侧（orchestration）对未知字段的纪律；
// 消费侧放宽未知字段才能在 orchestration 前滚时继续读，但**必填字段缺一即拒绝**。
type Protocol struct {
	ProtocolID          string         `json:"protocol_id"`
	Version             string         `json:"version"`
	ContentHash         string         `json:"content_hash"`
	RegistrationMode    string         `json:"registration_mode"`
	EvidenceEligibility string         `json:"evidence_eligibility"`
	UniverseRef         ProtocolRef    `json:"universe_ref"`
	BaseRunSpec         BaseRunSpec    `json:"base_run_spec"`
	WFAPlan             WFAPlan        `json:"wfa_plan"`
	PurgeEmbargo        PurgeEmbargo   `json:"purge_embargo"`
	ParameterSpace      map[string]any `json:"parameter_space"`
	TrialBudget         TrialBudget    `json:"trial_budget"`
}

// PurgeEmbargo 是协议的必填隔离带（设计 §2.4）：两项非负、合计 ≥1。
//
// 与请求侧 `client.PurgeEmbargo` 是同一语义，但这里**必填**：协议没有
// 「没配隔离带」这个选项，缺了就等于把 OOS 证据的合法性丢了。
type PurgeEmbargo struct {
	PurgeDays   int `json:"purge_days"`
	EmbargoDays int `json:"embargo_days"`
}

// Gap 返回训练段与测试段之间应空出的交易日总数。
func (p PurgeEmbargo) Gap() int { return p.PurgeDays + p.EmbargoDays }

// Validate 检查读回的协议本身可用（不是「与 ref 一致」，那是 ValidateRef）。
func (p *Protocol) Validate() error {
	if p == nil {
		return fmt.Errorf("%w: 协议读回为空", ErrProtocolInvalid)
	}
	if strings.TrimSpace(p.ProtocolID) == "" || strings.TrimSpace(p.Version) == "" {
		return fmt.Errorf("%w: 协议缺 protocol_id/version", ErrProtocolInvalid)
	}
	if p.Version != "v1" {
		return fmt.Errorf("%w: M0 只接受 version=v1，实际 %q", ErrProtocolInvalid, p.Version)
	}
	if !isLowerHex(p.ContentHash, 64) {
		return fmt.Errorf("%w: 协议 content_hash 缺失或非 64 位小写 hex（实际 %q）", ErrProtocolInvalid, p.ContentHash)
	}
	if p.RegistrationMode != RegistrationRetrospectiveReplay {
		return fmt.Errorf("%w: M0 只接受 registration_mode=%q，实际 %q",
			ErrProtocolInvalid, RegistrationRetrospectiveReplay, p.RegistrationMode)
	}
	if p.EvidenceEligibility != EligibilityResearchOnly {
		return fmt.Errorf("%w: M0 只接受 evidence_eligibility=%q，实际 %q",
			ErrProtocolInvalid, EligibilityResearchOnly, p.EvidenceEligibility)
	}
	if err := p.TrialBudget.Validate(); err != nil {
		return err
	}
	if err := p.BaseRunSpec.Validate(); err != nil {
		return err
	}
	if err := p.WFAPlan.Validate(); err != nil {
		return err
	}
	if p.PurgeEmbargo.PurgeDays < 0 || p.PurgeEmbargo.EmbargoDays < 0 {
		return fmt.Errorf("%w: purge_embargo 两项必须非负（实际 purge=%d embargo=%d）",
			ErrProtocolInvalid, p.PurgeEmbargo.PurgeDays, p.PurgeEmbargo.EmbargoDays)
	}
	if p.PurgeEmbargo.Gap() < 1 {
		return fmt.Errorf("%w: purge_embargo 合计必须 ≥1 个交易日（实际 %d）", ErrProtocolInvalid, p.PurgeEmbargo.Gap())
	}
	if err := validateScalarSpace(p.ParameterSpace); err != nil {
		return err
	}
	if err := p.UniverseRef.Validate(); err != nil {
		return fmt.Errorf("协议 universe_ref 不合法: %w", err)
	}
	return nil
}

// Validate 检查冻结的基座运行参数完整（缺字段一律拒绝，不补默认）。
func (b BaseRunSpec) Validate() error {
	if strings.TrimSpace(b.Strategy) == "" {
		return fmt.Errorf("%w: base_run_spec.strategy 不能为空", ErrProtocolInvalid)
	}
	if !isDate(b.StartDate) || !isDate(b.EndDate) {
		return fmt.Errorf("%w: base_run_spec 日期必须为 YYYY-MM-DD，实际 %q..%q",
			ErrProtocolInvalid, b.StartDate, b.EndDate)
	}
	if b.EndDate < b.StartDate {
		return fmt.Errorf("%w: base_run_spec 结束日期早于开始日期（%s < %s）",
			ErrProtocolInvalid, b.EndDate, b.StartDate)
	}
	if b.InitialCapital == nil || *b.InitialCapital <= 0 {
		return fmt.Errorf("%w: base_run_spec.initial_capital 必须存在且 >0（实际 %v）",
			ErrProtocolInvalid, b.InitialCapital)
	}
	if b.CommissionRate == nil || *b.CommissionRate < 0 {
		return fmt.Errorf("%w: base_run_spec.commission_rate 必须存在且 ≥0（实际 %v）",
			ErrProtocolInvalid, b.CommissionRate)
	}
	if b.SlippageRate == nil || *b.SlippageRate < 0 {
		return fmt.Errorf("%w: base_run_spec.slippage_rate 必须存在且 ≥0（实际 %v）",
			ErrProtocolInvalid, b.SlippageRate)
	}
	if strings.TrimSpace(b.FillTiming) == "" {
		return fmt.Errorf("%w: base_run_spec.fill_timing 不能为空", ErrProtocolInvalid)
	}
	if b.Seed == nil {
		return fmt.Errorf("%w: base_run_spec.seed 必须存在（缺键不是「用默认」）", ErrProtocolInvalid)
	}
	return nil
}

// Validate 检查窗口计划四项都是正整数 —— 任何一项缺失或 ≤0 都会让 core
// 回落到默认 250/60/60，等于协议没有冻结窗口。
func (w WFAPlan) Validate() error {
	for _, f := range []struct {
		name string
		val  int
	}{
		{"train_days", w.TrainDays}, {"test_days", w.TestDays},
		{"step_days", w.StepDays}, {"min_train_days", w.MinTrainDays},
	} {
		if f.val <= 0 {
			return fmt.Errorf("%w: wfa_plan.%s 必须是正整数，实际 %d（0 会被 core 读成「用默认」）",
				ErrProtocolInvalid, f.name, f.val)
		}
	}
	return nil
}

// Validate 检查预算与计数规则：max_trials 为正，counting_rule 固定 attempts。
func (t TrialBudget) Validate() error {
	if t.MaxTrials <= 0 {
		return fmt.Errorf("%w: trial_budget.max_trials 必须为正，实际 %d", ErrProtocolInvalid, t.MaxTrials)
	}
	if t.CountingRule != CountingRuleAttempts {
		return fmt.Errorf("%w: trial_budget.counting_rule 在 M0 固定为 %q，实际 %q",
			ErrProtocolInvalid, CountingRuleAttempts, t.CountingRule)
	}
	return nil
}

// ValidateRef 检查客户端手里的 ref 与读回协议一致：id/version/hash 任何一项
// 不符都拒绝（设计 §3.4：hash 不匹配 → 409 ref_hash_mismatch；不得隐式解析）。
func (p *Protocol) ValidateRef(ref ProtocolRef) error {
	if err := ref.Validate(); err != nil {
		return err
	}
	if p == nil {
		return fmt.Errorf("%w: 协议读回为空", ErrProtocolInvalid)
	}
	if p.ProtocolID != ref.ProtocolID || p.Version != ref.Version {
		return fmt.Errorf("%w: ref 指向 %s/%s，读回是 %s/%s",
			ErrProtocolInvalid, ref.ProtocolID, ref.Version, p.ProtocolID, p.Version)
	}
	if p.ContentHash != ref.ContentHash {
		return fmt.Errorf("%w: content_hash 不匹配（ref=%s，已登记=%s）",
			ErrProtocolInvalid, ref.ContentHash, p.ContentHash)
	}
	return nil
}

// Universe 是 data `GET /internal/research/universes/{id}/{version}` 的消费侧读形状。
type Universe struct {
	UniverseID  string   `json:"universe_id"`
	Version     string   `json:"version"`
	ContentHash string   `json:"content_hash"`
	Symbols     []string `json:"symbols"`
}

// ValidateRef 检查 universe ref 与读回成员表一致；symbols 必须升序去重
// （协议与登记侧都按这个口径冻结，顺序不一致意味着读回的不是同一份对象）。
func (u *Universe) ValidateRef(ref ProtocolRef) error {
	if err := ref.Validate(); err != nil {
		return fmt.Errorf("universe_ref 不合法: %w", err)
	}
	if u == nil {
		return fmt.Errorf("%w: universe 读回为空", ErrProtocolInvalid)
	}
	if u.UniverseID != ref.ProtocolID || u.Version != ref.Version {
		return fmt.Errorf("%w: universe_ref 指向 %s/%s，读回是 %s/%s",
			ErrProtocolInvalid, ref.ProtocolID, ref.Version, u.UniverseID, u.Version)
	}
	if u.ContentHash != ref.ContentHash {
		return fmt.Errorf("%w: universe content_hash 不匹配（ref=%s，已登记=%s）",
			ErrProtocolInvalid, ref.ContentHash, u.ContentHash)
	}
	if len(u.Symbols) == 0 {
		return fmt.Errorf("%w: universe symbols 为空（空票池不得按默认放行）", ErrProtocolInvalid)
	}
	for i := 1; i < len(u.Symbols); i++ {
		if u.Symbols[i] < u.Symbols[i-1] {
			return fmt.Errorf("%w: universe symbols 必须升序（%s 出现在 %s 之后）",
				ErrProtocolInvalid, u.Symbols[i-1], u.Symbols[i])
		}
		if u.Symbols[i] == u.Symbols[i-1] {
			return fmt.Errorf("%w: universe symbols 有重复项 %s", ErrProtocolInvalid, u.Symbols[i])
		}
	}
	return nil
}

// Plan 是一次「按冻结协议重放」的生效值：日期、票池、搜索窗口、trial 上限，
// 以及协议冻结的窗口计划与隔离带（供状态读面与联调核对）。
//
// 它不是协议对象本身，而是 agent 侧把协议投影成自己循环能用的口径 ——
// 请求里能覆盖的字段都必须先过 CheckOverrides。
type Plan struct {
	Protocol     *Protocol
	Universe     *Universe
	StartDate    string
	EndDate      string
	Symbols      []string
	LookbackDays int
	MaxTrials    int
	WFAPlan      WFAPlan
	PurgeEmbargo PurgeEmbargo
}

// BuildPlan 从读回的协议与宇宙派生生效值；缺任一冻结值即拒绝（不补默认）。
func BuildPlan(p *Protocol, u *Universe) (*Plan, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	if err := u.ValidateRef(p.UniverseRef); err != nil {
		return nil, err
	}
	lb, ok := intValue(p.ParameterSpace["lookback_days"])
	if !ok || lb <= 0 {
		return nil, fmt.Errorf("%w: parameter_space.lookback_days 必须是正整数（实际 %v）；"+
			"agent 的搜索空间不得在协议之外扩张", ErrProtocolInvalid, p.ParameterSpace["lookback_days"])
	}
	return &Plan{
		Protocol:     p,
		Universe:     u,
		StartDate:    p.BaseRunSpec.StartDate,
		EndDate:      p.BaseRunSpec.EndDate,
		Symbols:      append([]string(nil), u.Symbols...),
		LookbackDays: lb,
		MaxTrials:    p.TrialBudget.MaxTrials,
		WFAPlan:      p.WFAPlan,
		PurgeEmbargo: p.PurgeEmbargo,
	}, nil
}

// validateScalarSpace 检查 parameter_space 的值是标量（设计 §3.2 规则 5）：
// 对象/数组/null 都不允许 —— 冻结映射的每个值必须是可逐字节比较的标量。
func validateScalarSpace(space map[string]any) error {
	if len(space) == 0 {
		return fmt.Errorf("%w: parameter_space 不能为空（协议必须冻结搜索空间）", ErrProtocolInvalid)
	}
	for key, v := range space {
		switch v.(type) {
		case string, bool, int, int64, float64, json.Number:
			// 标量
		default:
			return fmt.Errorf("%w: parameter_space[%q] 必须是标量（string/number/bool），实际 %T",
				ErrProtocolInvalid, key, v)
		}
	}
	return nil
}

// Overrides 是调用方请求里可能与冻结值冲突的字段。
//
// 零值 = 没提供（用冻结值），不表示「请求要 0」。
type Overrides struct {
	StartDate   string
	EndDate     string
	StockPool   []string
	LookbackMin int
	LookbackMax int
	MaxTries    int
}

// OverrideError 点名被拒绝的覆盖字段 —— 只回一句「参数非法」会让调用方
// 不知道该删哪个字段。
type OverrideError struct {
	Field  string
	Detail string
}

func (e *OverrideError) Error() string {
	return fmt.Sprintf("字段 %s 覆盖了协议冻结值：%s", e.Field, e.Detail)
}

// Is lets errors.Is(err, ErrFrozenOverride) match any override rejection.
func (e *OverrideError) Is(target error) bool { return target == ErrFrozenOverride }

// ErrFrozenOverride 是「请求覆盖冻结值」的哨兵（→ 400 protocol_override）。
var ErrFrozenOverride = errors.New("request overrides frozen protocol values")

// ErrTrialBudgetExhausted 是请求的 max_tries 超过协议预算的哨兵（→ 409）。
var ErrTrialBudgetExhausted = errors.New("trial budget exhausted")

// CheckOverrides 拒绝任何与冻结值不一致的请求字段。
//
// 票池要求与 universe symbols **逐项相等**（顺序无关，按集合比对）：协议冻结的
// 就是那份成员表，多一只少一只都是另一份研究。
func (p *Plan) CheckOverrides(req Overrides) error {
	if req.StartDate != "" && req.StartDate != p.StartDate {
		return &OverrideError{Field: "start_date", Detail: fmt.Sprintf("请求 %s，冻结 %s", req.StartDate, p.StartDate)}
	}
	if req.EndDate != "" && req.EndDate != p.EndDate {
		return &OverrideError{Field: "end_date", Detail: fmt.Sprintf("请求 %s，冻结 %s", req.EndDate, p.EndDate)}
	}
	if len(req.StockPool) > 0 && !sameSymbolSet(req.StockPool, p.Symbols) {
		return &OverrideError{Field: "stock_pool", Detail: fmt.Sprintf(
			"请求 %d 只，冻结的 universe 是 %d 只；逐项不一致（多/少/换票都算另一份研究）",
			len(req.StockPool), len(p.Symbols))}
	}
	if req.LookbackMin > 0 && req.LookbackMin != p.LookbackDays {
		return &OverrideError{Field: "lookback_min", Detail: fmt.Sprintf("请求 %d，冻结 %d", req.LookbackMin, p.LookbackDays)}
	}
	if req.LookbackMax > 0 && req.LookbackMax != p.LookbackDays {
		return &OverrideError{Field: "lookback_max", Detail: fmt.Sprintf("请求 %d，冻结 %d", req.LookbackMax, p.LookbackDays)}
	}
	if req.MaxTries > 0 && req.MaxTries > p.MaxTrials {
		return fmt.Errorf("%w: 请求 max_tries=%d 超过协议 trial_budget.max_trials=%d",
			ErrTrialBudgetExhausted, req.MaxTries, p.MaxTrials)
	}
	return nil
}

// Tries 返回本次实际使用的尝试上限：未提供取默认，再按预算截断。
func (p *Plan) Tries(requested int, fallback int) int {
	if requested <= 0 {
		requested = fallback
	}
	if requested > p.MaxTrials {
		requested = p.MaxTrials
	}
	return requested
}

// Context 生成这次尝试的 research_context；trialID 来自 orchestration 的 replay 受理。
func (p *Plan) Context(trialID string) Context {
	return FrozenContext(*p.ProtocolRef(), trialID, p.Protocol.RegistrationMode, p.Protocol.EvidenceEligibility)
}

// ProtocolRef 返回协议的线上坐标。
func (p *Plan) ProtocolRef() *ProtocolRef {
	return &ProtocolRef{
		ProtocolID:  p.Protocol.ProtocolID,
		Version:     p.Protocol.Version,
		ContentHash: p.Protocol.ContentHash,
	}
}

// Marshal 用于把 research_context 原样写进实验参数；失败即返回错误，不静默丢字段。
func (c Context) Marshal() (map[string]any, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func sameSymbolSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	as := append([]string(nil), a...)
	bs := append([]string(nil), b...)
	sort.Strings(as)
	sort.Strings(bs)
	for i := range as {
		if as[i] != bs[i] {
			return false
		}
	}
	return true
}

func isLowerHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func isDate(s string) bool {
	t, err := time.Parse("2006-01-02", s)
	return err == nil && t.Format("2006-01-02") == s
}

// intValue 接受 JSON 数字的常见落点（float64 / int / json.Number）与字符串数字。
func intValue(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		if n != float64(int(n)) {
			return 0, false
		}
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	default:
		return 0, false
	}
}
