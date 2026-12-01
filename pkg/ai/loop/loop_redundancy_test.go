package loop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"tellurion-agent/pkg/ai/pipeline"
	"tellurion-agent/pkg/ai/validation"
)

// 冗余维的输入来自「本轮已有策略」（V2 P1b）。
//
// 这一维问的是：这条新策略跟组合里已有的那些是不是同一件事。真实探索轮次
// 里「已有」的最直接来源就是**本轮已经跑成功的那些尝试** —— 不加这条线，
// 聚合器里那套 Existing 逻辑在生产路径上永远收不到输入，整维恒为未评估。

// correlatedTryRunner 让每一次尝试都围绕同一条收益主线，只差一点噪声。
//
// 这正是冗余维要抓的东西：一轮参数探索试出来的一堆结果，看着各是各的，
// 其实是同一个风险来源 —— 相关性会把这件事戳穿。
type correlatedTryRunner struct {
	base []float64
}

func (r *correlatedTryRunner) Execute(ctx context.Context, _ string, _ pipeline.BacktestRunner) (*pipeline.Result, error) {
	seq := pipeline.ExperimentContextFrom(ctx).Seq
	own := deterministicSeries(len(r.base), int64(101+seq*37))
	returns := make([]float64, len(r.base))
	for i := range returns {
		returns[i] = 0.95*r.base[i] + 0.05*own[i]
	}
	return &pipeline.Result{
		Status:         pipeline.StageComplete,
		BacktestResult: backtestFromReturns(returns),
	}, nil
}

// deterministicSeries 是确定性伪随机：测试自己不能引入非确定性。
func deterministicSeries(n int, seed int64) []float64 {
	x := seed
	out := make([]float64, n)
	for i := range out {
		x = (x*1103515245 + 12345) % 2147483648
		out[i] = float64(x)/2147483648.0*0.04 - 0.02
	}
	return out
}

// backtestFromReturns 把一条收益序列接成回测结果。
func backtestFromReturns(returns []float64) *domain.BacktestResult {
	start := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
	values := make([]domain.PortfolioValue, len(returns)+1)
	eq := 1_000_000.0
	values[0] = domain.PortfolioValue{Date: start, TotalValue: eq}
	for i, r := range returns {
		eq *= 1 + r
		values[i+1] = domain.PortfolioValue{Date: start.AddDate(0, 0, i+1), TotalValue: eq}
	}
	return &domain.BacktestResult{
		SharpeRatio:     1.0,
		TotalReturn:     eq/1_000_000.0 - 1,
		TotalTrades:     1,
		PortfolioValues: values,
		Trades: []domain.Trade{{
			Symbol: "600000.SH", Direction: domain.DirectionLong,
			Quantity: 1000, Price: 50, Timestamp: start,
		}},
	}
}

// 第 1 次还没有「已有策略」—— 必须诚实记未评估；从第 2 次起，
// 之前的成功尝试就是冗余维的已有输入，且结论要是真的（带读数与理由）。
func TestLoop_RedundancyUsesPriorAttempts(t *testing.T) {
	runner := &correlatedTryRunner{base: deterministicSeries(300, 4242)}

	out, err := NewController(runner, stepProposer{}, nil).WithCommittee(approvingCommittee{}).Run(context.Background(), Config{MaxTries: 4})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(out.Tries) != 4 {
		t.Fatalf("应跑满 4 次，实际 %d", len(out.Tries))
	}

	// 第 1 次：本轮还没有已有策略，冗余维只能未评估（缺输入 ≠ 通过）。
	first := out.Tries[0].Verdict
	if first == nil {
		t.Fatal("第 1 次成功了，应有 Verdict")
	}
	if _, ok := first.Dimensions[validation.DimensionRedundancy]; ok {
		t.Fatalf("第 1 次还没有已有策略，冗余维不该给出概率：%v", first.Dimensions)
	}
	if !unassessed(first.Unassessed, validation.DimensionRedundancy) {
		t.Fatalf("第 1 次的冗余维应记进 Unassessed，实际 %v", first.Unassessed)
	}

	// 第 4 次：前面 3 次成功尝试都该进 Existing。
	last := out.Tries[3].Verdict
	if last == nil {
		t.Fatal("第 4 次成功了，应有 Verdict")
	}
	if _, ok := last.Dimensions[validation.DimensionRedundancy]; !ok {
		t.Fatalf("前 3 次成功尝试应成为冗余维的已有输入，实际未评估：%v", last.Unassessed)
	}
	if unassessed(last.Unassessed, validation.DimensionRedundancy) {
		t.Fatalf("冗余维已评估，不该再记进 Unassessed：%v", last.Unassessed)
	}
	if last.Redundancy == nil {
		t.Fatal("冗余维的完整结果必须挂在 verdict 上，读数才查得到")
	}
	if last.Redundancy.Compared != 3 {
		t.Fatalf("应跟前 3 次尝试比较，实际 %d 条", last.Redundancy.Compared)
	}

	// 这一轮的尝试都围着同一条收益主线转 —— 结论必须是「高度相关」，
	// 而不是一个看起来 OK 的中性值。
	if last.Redundancy.MaxAbsCorr < validation.HighCorrThreshold {
		t.Fatalf("同一主线的尝试应被判高相关，实际 |ρ|=%.3f", last.Redundancy.MaxAbsCorr)
	}
	var flagged bool
	for _, c := range last.Challenges {
		if c.Dimension == validation.DimensionRedundancy &&
			c.Severity == validation.SeverityBlocking &&
			strings.Contains(c.Message, "本轮第") {
			flagged = true
			t.Logf("冗余质疑：%s", c.Message)
		}
	}
	if !flagged {
		t.Fatalf("准重复的尝试必须出 blocking 质疑并点名是哪一次，实际：%+v", last.Challenges)
	}

	// 读数证据要落在 verdict 原文里，不能只在测试日志里说一句。
	var note string
	for _, c := range last.Challenges {
		if c.Dimension == validation.DimensionRedundancy && c.Severity == validation.SeverityNote {
			note = c.Message
			break
		}
	}
	if note == "" || !strings.Contains(note, "3 条") {
		t.Fatalf("冗余维的读数说明应写清比较了几条已有策略，实际 %q", note)
	}

	// 落盘的那份 verdict 是它的 JSON 形态（handler 直接 marshal 进
	// ai.experiments）—— 读数必须在这份原文里，不在测试日志里。
	raw, err := json.Marshal(last)
	if err != nil {
		t.Fatalf("verdict 序列化失败: %v", err)
	}
	for _, want := range []string{
		`"redundancy":{"compared":3`,
		`"max_corr_name":"本轮第`,
		`"sample_size":`,
	} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("裁决原文里缺少 %s：%s", want, raw)
		}
	}
}

func unassessed(xs []string, dim string) bool {
	for _, x := range xs {
		if x == dim {
			return true
		}
	}
	return false
}
