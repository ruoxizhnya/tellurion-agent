package pipeline

// 本金（initial_capital）**来源单一**的判据（CORE-AGENT-BACKTEST-INITIAL-CAPITAL-DRIFT ③-1）。
//
// core 自 AD-3 起要求本金必填。agent 侧的唯一合法来源是**当前这次运行**的 YAML
// 配置 `backtest.initial_capital`：pipeline 解析完 YAML 后经
// client.WithInitialCapital 下传，runner 侧原样搬进出网体。
//
// 本文件钉住「它真的来自 YAML、且逐次不同」这件事：
//   - 两次运行声明两个不同的值（250000 / 700000）→ runner 读到的就是各自那个数。
//     任何「写死 1e6」「进程级缓存」「装配期常量」都会当场红。
//   - YAML 没写这一项 → 下传的是 0，而不是被补成 1e6（补了就又变回兜底）。

import (
	"context"
	"sync"
	"testing"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-agent/pkg/ai/client"
)

// capitalRecordingRunner 记录每次回测从 ctx 里读到的本金声明。
type capitalRecordingRunner struct {
	mu      sync.Mutex
	capital []float64
	ok      []bool
}

func (r *capitalRecordingRunner) RunBacktest(
	ctx context.Context, _ string, _ []string, _, _ string,
) (*domain.BacktestResult, error) {
	return r.RunBacktestWithParams(ctx, "", nil, nil, "", "")
}

func (r *capitalRecordingRunner) RunBacktestWithParams(
	ctx context.Context, _ string, _ map[string]any, _ []string, _, _ string,
) (*domain.BacktestResult, error) {
	capital, ok := client.InitialCapitalFromContext(ctx)
	r.mu.Lock()
	r.capital = append(r.capital, capital)
	r.ok = append(r.ok, ok)
	r.mu.Unlock()
	return &domain.BacktestResult{TotalTrades: 3, SharpeRatio: 1.0}, nil
}

func (r *capitalRecordingRunner) last() (float64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.capital) == 0 {
		return 0, false
	}
	return r.capital[len(r.capital)-1], r.ok[len(r.ok)-1]
}

// capitalYAML 是一份带显式本金声明的表达式策略 YAML。
// initialCapital 为空串时**不写** backtest.initial_capital（用于「没声明」那一腿）。
//
// 锁定口径三键（V-40 · 候选 A）是另一条独立声明：它们缺了 pipeline 会在创建期
// fail-closed，本用例只关心本金，所以照常写全，避免两条闸门互相掩盖。
func capitalYAML(name, initialCapital string) string {
	backtest := "backtest:\n  start_date: \"2024-01-01\"\n  end_date: \"2024-06-01\"\n" +
		"  fill_timing: next_open\n  slippage_rate: 0.001\n  commission_rate: 0.0003\n"
	if initialCapital != "" {
		backtest += "  initial_capital: " + initialCapital + "\n"
	}
	return "strategy:\n  name: " + name + "\n  type: expression\n" +
		backtest +
		"expression:\n  signal:\n    expression: \"cs_rank(close) > 0.8\"\n    action: buy\n" +
		"    direction: long\n    lookback: 60\n  sizing:\n    method: equal\n"
}

// TestPipeline_BacktestCarriesYAMLInitialCapital 钉住单一来源与逐次生效。
func TestPipeline_BacktestCarriesYAMLInitialCapital(t *testing.T) {
	p := NewPipeline()
	runner := &capitalRecordingRunner{}

	_, err := p.ExecuteFromYAML(context.Background(), capitalYAML("capital_case_a", "250000"), runner)
	require.NoError(t, err)
	capital, ok := runner.last()
	require.True(t, ok, "回测这一步必须收到本金声明（ctx 里不能是空的）")
	assert.Equal(t, 250_000.0, capital, "本金必须来自这次 YAML 的 backtest.initial_capital")

	// 第二次换一个值：任何写死的常量 / 缓存都会在这里红。
	_, err = p.ExecuteFromYAML(context.Background(), capitalYAML("capital_case_b", "700000"), runner)
	require.NoError(t, err)
	capital, ok = runner.last()
	require.True(t, ok)
	assert.Equal(t, 700_000.0, capital, "每次运行都必须用自己那份声明，不许沿用上一次或默认值")
}

// TestPipeline_MissingInitialCapitalIsNotDefaulted：YAML 没写这一项时，
// pipeline 下传的是「未声明」，而不是替调用方补一个 1e6。
//
// V3.0 M0 起本金三态由 client 侧区分：「未声明」在读侧保持 ok=false，
// 由 runner 的部署默认兜底；「声明了正数」原样下传。这里钉住 pipeline
// 自身不发明默认值 —— 补了的话 core 会拿到一份本金不是调用方意图、
// 却看起来完全正常的回执（AD-3 删掉兜底正是为了这个）。
func TestPipeline_MissingInitialCapitalIsNotDefaulted(t *testing.T) {
	p := NewPipeline()
	runner := &capitalRecordingRunner{}

	_, err := p.ExecuteFromYAML(context.Background(), capitalYAML("capital_case_missing", ""), runner)
	require.NoError(t, err)
	capital, ok := runner.last()
	require.False(t, ok, "缺声明必须保持「未声明」（ok=false），不得把它伪装成一份本金")
	assert.Zero(t, capital, "pipeline 不得把缺失的本金补成 1e6")
}
