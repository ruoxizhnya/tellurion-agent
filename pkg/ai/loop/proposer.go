package loop

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"time"

	"tellurion-agent/pkg/ai/memory"
	"tellurion-agent/pkg/ai/search"
)

// RandomProposer 在搜索空间里均匀随机采样。
//
// 它是基线，不是凑数的：没有随机对照，就说不清 TPE 到底带来了多少东西 ——
// 「用了优化算法」和「优化算法真的有用」是两回事。
type RandomProposer struct {
	space *search.SearchSpace
	rng   *rand.Rand
}

// NewRandomProposer 构造随机提议者。seed 固定则结果可复现 —— 一轮探索要能
// 重放，随机源就不能是全局的。
func NewRandomProposer(space *search.SearchSpace, seed int64) *RandomProposer {
	return &RandomProposer{space: space, rng: rand.New(rand.NewSource(seed))}
}

// Suggest 无父代 —— 随机采样不基于任何历史，说它「衍生自某次尝试」是假的。
func (p *RandomProposer) Suggest(observed []Observation) Suggestion {
	return Suggestion{
		Params:     sampleUniform(p.space, p.rng),
		ParentSeq:  nil,
		Hypothesis: fmt.Sprintf("随机探索（第 %d 次）", len(observed)+1),
	}
}

// TPEProposer 用 TPE 采样：把已观测的尝试喂给它，在「好参数」附近继续找。
type TPEProposer struct {
	opt   *search.TPEOptimizer
	space *search.SearchSpace
	seed  int64
}

// NewTPEProposer 构造 TPE 提议者。前若干次（nStartupTrials）它自己会退化为
// 随机采样 —— 历史太少时拟合出来的分布没有意义。
//
// seed 由调用方显式给出；它写进 Hypothesis，随 ai.experiments 落库留痕。
func NewTPEProposer(space *search.SearchSpace, seed int64) *TPEProposer {
	return &TPEProposer{opt: search.NewTPEOptimizer(seed), space: space, seed: seed}
}

// ⚠️ 参数名必须与意图参数同名（例如 lookback_days），覆盖才会生效。
// 写成 lookback 之类的别名**不会报错**，只是参数进不了表达式 —— 整轮搜索
// 会静默退化成「同一个策略跑 N 遍」。这是本设计里最容易踩的坑，
// 因为错配没有任何信号。
//
// Suggest 的父子语义：TPE 是在「好参数所在区间」里采样，所以说它衍生自
// 当前最优那次尝试。这是近似，不是严格的遗传父代 —— 写清楚免得日后被
// 当成精确谱系去解读。
func (p *TPEProposer) Suggest(observed []Observation) Suggestion {
	// 失败的尝试不喂给 TPE：它的 Value 是 0 而实际含义是「没跑出来」，
	// 喂进去等于告诉算法这组参数值得 0 分，会把分布带偏。
	history := make([]*search.Trial, 0, len(observed))
	for _, o := range observed {
		if !o.OK {
			continue
		}
		history = append(history, &search.Trial{
			ID: o.Seq, Params: o.Params, Value: o.Value, State: "completed",
		})
	}

	parent := bestSeq(observed)
	if parent == nil {
		return Suggestion{
			Params:     p.opt.Suggest(p.space, history),
			Hypothesis: fmt.Sprintf("TPE(seed=%d) 起步：还没有成功观测，先随机铺点", p.seed),
		}
	}
	return Suggestion{
		Params:     p.opt.Suggest(p.space, history),
		ParentSeq:  parent,
		Hypothesis: fmt.Sprintf("TPE(seed=%d)：在第 %d 次（当前最优）附近采样", p.seed, *parent),
	}
}

// bestSeq 返回目前最优尝试的 seq；一次都没成功时为 nil。
func bestSeq(observed []Observation) *int {
	var best *int
	var bestVal float64
	for i := range observed {
		o := &observed[i]
		if !o.OK {
			continue
		}
		if best == nil || o.Value < bestVal {
			seq := o.Seq
			best = &seq
			bestVal = o.Value
		}
	}
	return best
}

// sampleUniform 在搜索空间里均匀采样，支持 int / float / categorical。
func sampleUniform(space *search.SearchSpace, rng *rand.Rand) map[string]any {
	out := make(map[string]any, len(space.Params))
	for _, d := range space.Params {
		switch d.Type {
		case "int":
			span := int(d.Max-d.Min) + 1
			if span < 1 {
				span = 1
			}
			out[d.Name] = int(d.Min) + rng.Intn(span)
		case "categorical":
			if len(d.Choices) > 0 {
				out[d.Name] = d.Choices[rng.Intn(len(d.Choices))]
			}
		default: // float
			out[d.Name] = d.Min + rng.Float64()*(d.Max-d.Min)
		}
	}
	return out
}

// ─── V-41 P5 · 跨轮次记忆 ──────────────────────────────────────────────

// MemoryRecall 是经验库的召回面。*memory.Store 满足它。
type MemoryRecall interface {
	Recall(ctx context.Context, q memory.Query) (memory.RecallResult, error)
}

// MemoryAttribution 是「哪条记忆影响了哪个决策」的写入面。
// *memory.Store 满足它。
type MemoryAttribution interface {
	RecordDecision(ctx context.Context, d memory.Decision) error
}

// MemoryProposer 给任意 Proposer 套上经验召回：记忆只影响「理由」与归因，
// 不直接改参数。
//
// 为什么不让记忆改参数：参数是搜索算法按本轮观测推的，跨轮次的旧经验改它，
// 就等于让上一轮的市场状态替这一轮做决定。记忆的正确用途是提示「这个方向
// 以前成/败在哪」，由人（或下一轮的搜索）去消化。
type MemoryProposer struct {
	ctx    context.Context
	inner  Proposer
	recall MemoryRecall
	regime string
	now    func() time.Time
}

// NewMemoryProposer 包装内层提议者。regime 为空表示不限市场状态。
func NewMemoryProposer(ctx context.Context, inner Proposer, recall MemoryRecall, regime string) *MemoryProposer {
	if ctx == nil {
		ctx = context.Background()
	}
	return &MemoryProposer{ctx: ctx, inner: inner, recall: recall, regime: regime, now: time.Now}
}

// WithClock 替换时钟（测试用）。
func (p *MemoryProposer) WithClock(f func() time.Time) *MemoryProposer {
	p.now = f
	return p
}

// Suggest 先拿内层提议，再按 regime 召回经验并写进理由与 MemoryRefs。
//
// 读不到经验时**降级为无记忆**并写明原因，不阻塞探索：经验库是增益，不是
// 依赖。但降级必须留痕 —— 静默的无记忆与「真的没有相关经验」看起来一样，
// 事后就无法判断这轮是「没用上」还是「读不到」。
func (p *MemoryProposer) Suggest(observed []Observation) Suggestion {
	sug := p.inner.Suggest(observed)
	if p.recall == nil {
		sug.MemoryNote = "经验库未接入"
		sug.Hypothesis = mergeHypothesis(sug.Hypothesis, sug.MemoryNote)
		return sug
	}

	res, err := p.recall.Recall(p.ctx, memory.Query{Regime: p.regime, Now: p.now()})
	if err != nil {
		sug.MemoryNote = fmt.Sprintf("经验库读取失败（%v），降级为无记忆", err)
		sug.Hypothesis = mergeHypothesis(sug.Hypothesis, sug.MemoryNote)
		return sug
	}

	notes := make([]string, 0, 4)
	if len(res.Expired) > 0 {
		notes = append(notes, fmt.Sprintf("%d 条经验已过期，未采用", len(res.Expired)))
	}
	if len(res.Conflicts) > 0 {
		// 矛盾不解决、也不藏：两条都带出来，点名说「别单取最新」。
		notes = append(notes, fmt.Sprintf("%d 组经验互相矛盾（同一主张下成功与失败并存），需人工裁定，不得单取最新",
			len(res.Conflicts)))
	}
	if len(res.Entries) == 0 {
		if len(notes) == 0 {
			notes = append(notes, "没有可用经验")
		}
		sug.MemoryNote = strings.Join(notes, "；")
		sug.Hypothesis = mergeHypothesis(sug.Hypothesis, "记忆: "+sug.MemoryNote)
		return sug
	}

	// 引用全部可用条目：矛盾时也把双方都带上，让下游看见冲突全貌。
	sug.MemoryRefs = make([]string, 0, len(res.Entries))
	explanations := make([]string, 0, 3)
	for i, e := range res.Entries {
		sug.MemoryRefs = append(sug.MemoryRefs, e.ID)
		if i < 3 {
			explanations = append(explanations, fmt.Sprintf("[%s] %s", e.Outcome, e.Explanation))
		}
	}
	notes = append([]string{fmt.Sprintf("记忆 %d 条：%s", len(res.Entries), strings.Join(explanations, "；"))}, notes...)
	sug.MemoryNote = strings.Join(notes, "；")
	sug.Hypothesis = mergeHypothesis(sug.Hypothesis, "记忆: "+sug.MemoryNote)
	return sug
}

// mergeHypothesis 把记忆说明并进假设。假设是要落库的，记忆影响过它就得留痕。
func mergeHypothesis(hypothesis, note string) string {
	if hypothesis == "" {
		return note
	}
	return hypothesis + " | " + note
}
