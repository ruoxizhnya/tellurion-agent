// Package memory 是交易委员会的经验库（V2 §V-41 / I-V41.P4、P5）。
//
// 两条硬规则决定了它能拿来做什么：
//  1. **没有 provenance 的经验不入库** —— 说不清「从哪次实验/哪份回测来的」
//     经验无法复核，今天记住的东西明天就会变成不可辩驳的教条；
//  2. **过期与互相矛盾要报出来，不得静默取最新** —— 把两条相反的旧经验
//     按时间戳挑一条用，等于用「新」冒充「对」。
//
// 两种存储共用同一套口径（本文件是规则的唯一出处）：进程内 Store 与
// pkg/aistore.ExperienceStore（ai.experience 持久化，跨重启可查）。持久化
// 实现必须调用这里的 ValidateEntry / EntryID / DetectConflicts，而不是自己
// 再写一遍 —— 两份规则一定会漂移，而漂移的方向通常是「库里宽松、内存严格」。
package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	// ErrMissingProvenance 是条目说不清来源。
	ErrMissingProvenance = errors.New("memory: 经验条目缺少 provenance")
	// ErrMissingClaimKey 是条目没有「在讲哪件事」的键 —— 没有它就无法检出矛盾。
	ErrMissingClaimKey = errors.New("memory: 经验条目缺少 claim_key")
	// ErrMissingExplanation 是条目没有解释。
	ErrMissingExplanation = errors.New("memory: 经验条目缺少解释")
	// ErrUnknownOutcome 是结局取值不在 success/failure 之内。
	ErrUnknownOutcome = errors.New("memory: 未知结局")
	// ErrUnknownMemory 是决策引用了不存在的经验条目。
	ErrUnknownMemory = errors.New("memory: 引用了不存在的经验条目")
	// ErrEmptyDecision 是决策没有引用任何经验 —— 不该被记成「记忆驱动的决策」。
	ErrEmptyDecision = errors.New("memory: 决策没有引用任何经验条目")
	// ErrDecisionConflict 是同一决策 ID 被记成了不同的归属集合。
	ErrDecisionConflict = errors.New("memory: 同一决策 ID 的归属不一致")
)

// Outcome 是一条经验的结局。
type Outcome string

const (
	// OutcomeSuccess 这次尝试成立。
	OutcomeSuccess Outcome = "success"
	// OutcomeFailure 这次尝试失败 —— 失败经验比成功经验更值钱，必须留。
	OutcomeFailure Outcome = "failure"
)

// Provenance 说明一条经验从哪来、能回到哪里去核。
type Provenance struct {
	// Source 是来源类别：experiment / backtest / debate / human。
	Source string `json:"source"`
	// RefID 是来源产物的坐标（实验行 ID、回测 ID、辩论记录 ID）。
	RefID string `json:"ref_id"`
	// RunID 属于哪一轮探索（可为空，例如人工录入的经验）。
	RunID string `json:"run_id,omitempty"`
	// At 是这条来源产物产生的时刻。
	At time.Time `json:"at"`
	// Note 是补充说明（例如「第 3 窗口 OOS 塌了」）。
	Note string `json:"note,omitempty"`
}

// Validate 判定 provenance 是否足以支撑归因。
func (p Provenance) Validate() error {
	if strings.TrimSpace(p.Source) == "" || strings.TrimSpace(p.RefID) == "" {
		return fmt.Errorf("%w: 需要 source（experiment/backtest/debate/human）与 ref_id，实际 source=%q ref_id=%q",
			ErrMissingProvenance, p.Source, p.RefID)
	}
	return nil
}

// Entry 是一条经验记忆。
type Entry struct {
	ID string `json:"id"`
	// ClaimKey 是「这条记忆在讲哪件事」的键（例如 策略ID|参数指纹|regime）。
	// 矛盾检出靠它把两条说法对齐 —— 没有它，成功与失败永远无法相遇。
	ClaimKey string `json:"claim_key"`
	// Regime 是适用市场状态（可为空 = 未分状态）。
	Regime      string     `json:"regime,omitempty"`
	Outcome     Outcome    `json:"outcome"`
	Explanation string     `json:"explanation"`
	Provenance  Provenance `json:"provenance"`
	RecordedAt  time.Time  `json:"recorded_at"`
	// ValidUntil 是失效时刻（nil = 不过期）。过期条目仍留在库里，用于解释
	// 「为什么当时是这么判的」，但不再参与召回。
	ValidUntil *time.Time `json:"valid_until,omitempty"`
}

// Expired 判定条目在 now 时刻是否已过有效期。
func (e Entry) Expired(now time.Time) bool {
	return e.ValidUntil != nil && !now.Before(*e.ValidUntil)
}

// Decision 是一条「用了哪些记忆」的决策记录 —— 归因的反向索引。
type Decision struct {
	// ID 是决策坐标（例如 runID#seq）。
	ID      string `json:"id"`
	RunID   string `json:"run_id,omitempty"`
	Seq     int    `json:"seq,omitempty"`
	Summary string `json:"summary,omitempty"`
	// EntryIDs 是影响这条决策的记忆条目。空集合不允许 —— 没引用记忆的
	// 决策不是「记忆驱动的决策」，记进来只会污染归因。
	EntryIDs []string  `json:"entry_ids"`
	At       time.Time `json:"at"`
}

// Conflict 是同一 ClaimKey 下互相矛盾的记忆。
type Conflict struct {
	ClaimKey string  `json:"claim_key"`
	Entries  []Entry `json:"entries"`
	Reason   string  `json:"reason"`
}

// Query 是经验召回条件。
type Query struct {
	// Regime 为空表示不限市场状态。
	Regime string
	// ClaimKey 为空表示不限主题。
	ClaimKey string
	// Limit 限制返回条数（0 = 不限）。按记录时间倒序截断，但**不会**因此
	// 隐藏矛盾：Conflicts 在截断前就算好了。
	Limit int
	// Now 是判定过期与矛盾的时点（零值 = 存储时钟）。
	Now time.Time
}

// RecallResult 是召回结果。过期条目与被排除在可用集之外的东西都在这里
// 各占一栏 —— 「没召回」与「过期被排除」是两件事。
type RecallResult struct {
	// Entries 是可用（未过期）的记忆。
	Entries []Entry `json:"entries"`
	// Expired 是命中查询但已过期的记忆，报出来而不是默默丢掉。
	Expired []Entry `json:"expired,omitempty"`
	// Conflicts 是可用集里互相矛盾的分组，调用方必须显式处理。
	Conflicts []Conflict `json:"conflicts,omitempty"`
}

// Store 是进程内经验库。方法都可并发调用。
type Store struct {
	mu        sync.Mutex
	clock     func() time.Time
	entries   map[string]Entry
	order     []string
	decisions map[string]Decision
}

// NewStore 构造内存经验库。
func NewStore() *Store {
	return &Store{
		clock:     time.Now,
		entries:   map[string]Entry{},
		decisions: map[string]Decision{},
	}
}

// WithClock 替换时钟（测试用；返回自身便于链式构造）。
func (s *Store) WithClock(f func() time.Time) *Store {
	s.clock = f
	return s
}

// Put 写入一条经验。没有 provenance / claim_key / 解释的条目直接拒绝。
//
// 拒绝而不是「补默认值」：补一个假的来源，等于把不可复核的东西伪装成可复核。
func (s *Store) Put(_ context.Context, e Entry) (string, error) {
	if err := ValidateEntry(e); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.RecordedAt.IsZero() {
		e.RecordedAt = s.clock()
	}
	if e.ID == "" {
		e.ID = EntryID(e)
	}
	if _, exists := s.entries[e.ID]; !exists {
		s.order = append(s.order, e.ID)
	}
	s.entries[e.ID] = e
	return e.ID, nil
}

// ValidateEntry 是入库前的唯一口径（内存与持久化共用）。
//
// 失败即拒绝，不替调用方补默认值：补一个假的来源，等于把不可复核的东西
// 伪装成可复核。
func ValidateEntry(e Entry) error {
	if err := e.Provenance.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(e.ClaimKey) == "" {
		return ErrMissingClaimKey
	}
	if strings.TrimSpace(e.Explanation) == "" {
		return ErrMissingExplanation
	}
	if e.Outcome != OutcomeSuccess && e.Outcome != OutcomeFailure {
		return fmt.Errorf("%w: %q", ErrUnknownOutcome, e.Outcome)
	}
	return nil
}

// EntryID 由条目内容派生，保证同样的经验重复写入不会产生两条不同 ID。
func EntryID(e Entry) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|%s|%s|%s|%d",
		e.ClaimKey, e.Regime, e.Outcome, e.Provenance.Source, e.Provenance.RefID, e.RecordedAt.UnixNano())
	return "mem-" + hex.EncodeToString(h.Sum(nil))[:12]
}

// Recall 按条件召回经验：过期条目进 Expired，矛盾分组进 Conflicts，
// 可用条目按记录时间倒序返回。
func (s *Store) Recall(_ context.Context, q Query) (RecallResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := q.Now
	if now.IsZero() {
		now = s.clock()
	}

	var out RecallResult
	selected := make([]Entry, 0, len(s.order))
	for _, id := range s.order {
		e := s.entries[id]
		if q.Regime != "" && e.Regime != q.Regime {
			continue
		}
		if q.ClaimKey != "" && e.ClaimKey != q.ClaimKey {
			continue
		}
		if e.Expired(now) {
			out.Expired = append(out.Expired, e)
			continue
		}
		selected = append(selected, e)
	}
	sort.SliceStable(selected, func(i, j int) bool {
		return selected[i].RecordedAt.After(selected[j].RecordedAt)
	})
	out.Conflicts = DetectConflicts(selected)
	out.Entries = selected
	if q.Limit > 0 && len(out.Entries) > q.Limit {
		out.Entries = out.Entries[:q.Limit]
	}
	return out, nil
}

// Conflicts 返回全库当前的矛盾分组（不含已过期条目）。
func (s *Store) Conflicts(_ context.Context, now time.Time) ([]Conflict, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now.IsZero() {
		now = s.clock()
	}
	alive := make([]Entry, 0, len(s.order))
	for _, id := range s.order {
		if e := s.entries[id]; !e.Expired(now) {
			alive = append(alive, e)
		}
	}
	return DetectConflicts(alive), nil
}

// DetectConflicts 把同一 ClaimKey 下成功与失败并存的条目折成一个分组。
//
// 内存实现与 ai.experience 持久化实现共用它：矛盾检出不是「另写一条 SQL」，
// 而是同一口径 —— 否则重启后的事实会与重启前不一致。
func DetectConflicts(entries []Entry) []Conflict {
	byKey := map[string][]Entry{}
	keys := make([]string, 0, len(entries))
	for _, e := range entries {
		if _, ok := byKey[e.ClaimKey]; !ok {
			keys = append(keys, e.ClaimKey)
		}
		byKey[e.ClaimKey] = append(byKey[e.ClaimKey], e)
	}
	sort.Strings(keys)

	var out []Conflict
	for _, k := range keys {
		group := byKey[k]
		hasSuccess, hasFailure := false, false
		for _, e := range group {
			switch e.Outcome {
			case OutcomeSuccess:
				hasSuccess = true
			case OutcomeFailure:
				hasFailure = true
			}
		}
		if !hasSuccess || !hasFailure {
			continue
		}
		out = append(out, Conflict{
			ClaimKey: k,
			Entries:  group,
			Reason: fmt.Sprintf("同一 ClaimKey 下同时存在成功与失败经验（%d 条），不得静默取最新",
				len(group)),
		})
	}
	return out
}

// RecordDecision 记录「哪条/些记忆影响了哪个决策」。
//
// 引用的条目必须真实存在：允许引用不存在的 ID，等于允许伪造归因。
func (s *Store) RecordDecision(_ context.Context, d Decision) error {
	if err := ValidateDecision(d); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range d.EntryIDs {
		if _, ok := s.entries[id]; !ok {
			return fmt.Errorf("%w: %q", ErrUnknownMemory, id)
		}
	}
	if d.At.IsZero() {
		d.At = s.clock()
	}
	if prev, ok := s.decisions[d.ID]; ok && !SameIDs(prev.EntryIDs, d.EntryIDs) {
		return fmt.Errorf("%w: 决策 %q 已记录为 %v，本次为 %v",
			ErrDecisionConflict, d.ID, prev.EntryIDs, d.EntryIDs)
	}
	d.EntryIDs = append([]string(nil), d.EntryIDs...)
	s.decisions[d.ID] = d
	return nil
}

// DecisionsFor 回答「这条记忆影响了哪些决策」。
func (s *Store) DecisionsFor(_ context.Context, entryID string) ([]Decision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.decisions))
	for id := range s.decisions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var out []Decision
	for _, id := range ids {
		if containsID(s.decisions[id].EntryIDs, entryID) {
			out = append(out, s.decisions[id])
		}
	}
	return out, nil
}

// EntriesFor 回答「这条决策用了哪些记忆」。
func (s *Store) EntriesFor(_ context.Context, decisionID string) ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.decisions[decisionID]
	if !ok {
		return nil, fmt.Errorf("%w: 决策 %q", ErrUnknownMemory, decisionID)
	}
	out := make([]Entry, 0, len(d.EntryIDs))
	for _, id := range d.EntryIDs {
		out = append(out, s.entries[id])
	}
	return out, nil
}

// ValidateDecision 是决策入库前的唯一口径（内存与持久化共用）。
func ValidateDecision(d Decision) error {
	if strings.TrimSpace(d.ID) == "" {
		return fmt.Errorf("%w: 决策缺少 ID", ErrEmptyDecision)
	}
	if len(d.EntryIDs) == 0 {
		return ErrEmptyDecision
	}
	for _, id := range d.EntryIDs {
		if strings.TrimSpace(id) == "" {
			return fmt.Errorf("%w: 决策 %q 含空记忆引用", ErrEmptyDecision, d.ID)
		}
	}
	return nil
}

// SameIDs 判两组记忆引用是否是同一个集合（顺序无关、重复无关）。
func SameIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]int{}
	for _, id := range a {
		seen[id]++
	}
	for _, id := range b {
		if seen[id] == 0 {
			return false
		}
		seen[id]--
	}
	return true
}

func containsID(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}
