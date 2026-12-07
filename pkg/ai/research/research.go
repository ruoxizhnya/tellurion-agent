// Package research 是 V3.0 M0-01「协议化研究」的 agent 消费适配层。
//
// 契约形状的**唯一真相源**是 `github.com/ruoxizhnya/tellurion-contracts/research`
// （v0.25.1 起发布）：本包不声明任何重复的 wire 类型，只做三件事——
//
//  1. 把契约对象投影成探索循环要用的生效值（`Plan`）；
//  2. 校验「请求里可能与冻结值冲突的字段」（`CheckOverrides`）；
//  3. 把「旧请求」的标签 `legacy_unfrozen` 作为**本仓读面词**固定下来
//     （契约的 `ResearchContext` 只有 retrospective_replay 一态，legacy 轮次
//     因此不携带 research_context，只在轮次读面标 legacy/unfrozen）。
//
// 本包不重算 canonical/hash：`Validate()` 由契约自己派生并比对，本包只消费
// 结果。也不解析引用（对象存在与否由 owner 仓读回接口负责）。
package research

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	studied "github.com/ruoxizhnya/tellurion-contracts/research"
	"github.com/ruoxizhnya/tellurion-contracts/run"
)

// 冻结词表在契约里；这里只做再导出，避免调用方为一个常量多引一个包。
const (
	RegistrationRetrospectiveReplay = studied.RegistrationRetrospectiveReplay
	EvidenceResearchOnly            = studied.EvidenceResearchOnly
	CountingRuleAttempts            = studied.CountingRuleAttempts
)

// LegacyUnfrozen 是「没有 protocol_ref 的旧请求」在本仓读面上的标签。
//
// 它不是契约枚举（契约的 ResearchContext 只允许 retrospective_replay）：
// 旧轮次因此**不写** research_context，只在轮次状态里标 legacy/unfrozen，
// 保持既有行为且明确不可晋级。
const LegacyUnfrozen = "legacy_unfrozen"

// ErrProtocolInvalid 是协议/宇宙经契约 Validate 后被判不自洽时的哨兵。
//
// 契约自己的错误（`ErrHashMismatch` / `ErrInvalidSpec` / `ErrInvalidEnum` …）
// 原样保留在错误链里 —— 调用方既能 errors.Is 到本包哨兵，也能 errors.Is 到
// 契约哨兵，不会因为包一层就丢掉「到底是哪一种」。
var ErrProtocolInvalid = errors.New("research protocol invalid")

// ErrFrozenOverride 是「请求覆盖冻结值」的哨兵（→ 400 protocol_override）。
var ErrFrozenOverride = errors.New("request overrides frozen protocol values")

// ErrTrialBudgetExhausted 是请求的 max_tries 超过协议预算的哨兵（→ 409）。
var ErrTrialBudgetExhausted = errors.New("trial budget exhausted")

// Plan 是一次「按冻结协议重放」的生效值：日期、票池、搜索窗口、trial 上限，
// 以及协议冻结的窗口计划与隔离带（供启动响应与联调核对）。
//
// 字段全部来自契约对象，不做默认值填充：协议缺哪项，构建 Plan 时就拒绝。
type Plan struct {
	Protocol  *studied.ResearchProtocol
	Universe  *studied.UniverseSpec
	StartDate string
	EndDate   string
	// Symbols 是 universe 的显式成员（升序、去重由契约 Validate 保证）。
	Symbols []string
	// LookbackDays 取自 `parameter_space.lookback_days`：agent 的搜索空间
	// 不得在协议之外扩张，所以搜索上下界都钉在这一个值上。
	LookbackDays int
	MaxTrials    int
	WFAPlan      studied.WFAPlan
	PurgeEmbargo run.PurgeEmbargoSpec
}

// BuildPlan 从契约对象派生生效值；缺任一冻结值即拒绝（不补默认）。
func BuildPlan(p *studied.ResearchProtocol, u *studied.UniverseSpec) (*Plan, error) {
	if p == nil {
		return nil, fmt.Errorf("%w: 协议读回为空", ErrProtocolInvalid)
	}
	if u == nil {
		return nil, fmt.Errorf("%w: universe 读回为空", ErrProtocolInvalid)
	}
	if err := p.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrProtocolInvalid, err)
	}
	if err := u.Validate(); err != nil {
		return nil, fmt.Errorf("%w: universe 不合法: %w", ErrProtocolInvalid, err)
	}
	if u.UniverseID != p.UniverseRef.ID || u.Version != p.UniverseRef.Version ||
		u.ContentHash != p.UniverseRef.ContentHash {
		return nil, fmt.Errorf("%w: universe_ref 指向 %s/%s@%s，读回是 %s/%s@%s",
			ErrProtocolInvalid,
			p.UniverseRef.ID, p.UniverseRef.Version, p.UniverseRef.ContentHash,
			u.UniverseID, u.Version, u.ContentHash)
	}
	lb, err := lookbackFromSpace(p.ParameterSpace)
	if err != nil {
		return nil, err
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

// ProtocolRef 返回协议的线上坐标（契约类型，直接用于 replay 与读面）。
func (p *Plan) ProtocolRef() studied.ProtocolRef {
	return studied.ProtocolRef{
		ProtocolID:  p.Protocol.ProtocolID,
		Version:     p.Protocol.Version,
		ContentHash: p.Protocol.ContentHash,
	}
}

// Context 生成这次尝试的研究坐标（契约 ResearchContext）。
//
// trialID 来自 orchestration 的 replay 受理回执；缺失时调用方不应构造坐标，
// 契约 Validate 也会拒绝。
func (p *Plan) Context(trialID string) studied.ResearchContext {
	return studied.ResearchContext{
		ProtocolRef:         p.ProtocolRef(),
		TrialID:             trialID,
		RegistrationMode:    p.Protocol.RegistrationMode,
		EvidenceEligibility: p.Protocol.EvidenceEligibility,
	}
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
		return fmt.Errorf("%w: 请求 max_tries=%d 超过协议 trial_budget.max_trials=%d（按 attempt 计数）",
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

// ValidateProtocolRef 校验客户端手里的 ref 与读回协议一致（契约 §3.4：
// 三向不符即拒绝；不得用「最新版本」隐式解析）。
//
// 协议侧的 hash 已由契约 Validate 重算过，所以这里比的是「读回的对象身份」，
// 不是客户端自报值。
func ValidateProtocolRef(p *studied.ResearchProtocol, ref studied.ProtocolRef) error {
	if p == nil {
		return fmt.Errorf("%w: 协议读回为空", ErrProtocolInvalid)
	}
	if err := ref.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrProtocolInvalid, err)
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

// lookbackFromSpace 从冻结参数空间读 `lookback_days`：必须是正整数。
//
// 契约的 Scalar 只暴露 Kind/Text（canonical 语义由契约负责），这里按十进制
// 整数解析；小数、空串、其他类型一律拒绝 —— 搜索窗口不是可以「取整」的旋钮。
func lookbackFromSpace(space map[string]studied.Scalar) (int, error) {
	s, ok := space["lookback_days"]
	if !ok {
		return 0, fmt.Errorf("%w: parameter_space 缺 lookback_days（agent 的搜索空间不得在协议之外扩张）",
			ErrProtocolInvalid)
	}
	if s.Kind() != "number" {
		return 0, fmt.Errorf("%w: parameter_space.lookback_days 必须是正整数，实际 kind=%q text=%q",
			ErrProtocolInvalid, s.Kind(), s.Text())
	}
	raw := s.Text()
	if raw == "" || strings.Contains(raw, ".") || strings.ContainsAny(raw, "eE+-") {
		return 0, fmt.Errorf("%w: parameter_space.lookback_days 必须是正整数，实际 %q", ErrProtocolInvalid, raw)
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return 0, fmt.Errorf("%w: parameter_space.lookback_days 必须是正整数，实际 %q", ErrProtocolInvalid, raw)
	}
	return v, nil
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
