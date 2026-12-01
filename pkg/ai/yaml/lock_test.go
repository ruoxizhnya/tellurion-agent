package yaml

// 锁定口径声明面（V-40 · 候选 A）的判据：
//
//  1. 缺 `backtest.fill_timing` 就不许有锁 —— 本仓不提供默认值，错误必须点名
//     缺哪个键；
//  2. 指纹覆盖「策略版本 ⊕ 三值」：只改锁值 ⇒ 版本不变、指纹变；改策略内容
//     ⇒ 版本与指纹一起变；
//  3. 指纹不得与声明脱钩（Verify 复算不一致即拒）；
//  4. 代码里拼出来的 Config 不是策略产物，不能从它派生锁。

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tellurion-agent/pkg/ai/intent"
)

// lockYAML 构造一份表达式策略 YAML。lockBlock 直接拼进 backtest 段，便于
// 逐个键地制造「缺声明」。
func lockYAML(name, expr, lockBlock string) string {
	return "strategy:\n  name: " + name + "\n  type: expression\n" +
		"backtest:\n  start_date: \"2024-01-01\"\n  end_date: \"2024-06-01\"\n" +
		lockBlock +
		"expression:\n  signal:\n    expression: \"" + expr + "\"\n" +
		"    action: buy\n    direction: long\n    lookback: 20\n"
}

const fullLockBlock = "  fill_timing: next_open\n  slippage_rate: 0.001\n  commission_rate: 0.0003\n"

func deriveFromYAML(t *testing.T, yamlStr string) (*LockDeclaration, error) {
	t.Helper()
	resolved, err := ResolveExpression(yamlStr)
	require.NoError(t, err)
	return DeriveLock(resolved)
}

func TestDeriveLock_RequiresExplicitFillTiming(t *testing.T) {
	// 只缺 fill_timing：slippage / commission 都写全了，仍然必须拒。
	missing := "  slippage_rate: 0.001\n  commission_rate: 0.0003\n"
	_, err := deriveFromYAML(t, lockYAML("lock_missing_fill", "cs_rank(close) > 0.8", missing))
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrLockDeclarationMissing), "必须可按 ErrLockDeclarationMissing 分类")
	assert.Contains(t, err.Error(), "backtest.fill_timing", "错误必须点名缺哪个键")
	assert.NotContains(t, err.Error(), "slippage_rate（未声明）", "已声明的键不该被点名")

	// 对照：写全了就能派生 —— 证明上一条不是「任何 YAML 都拒」。
	lock, err := deriveFromYAML(t, lockYAML("lock_full", "cs_rank(close) > 0.8", fullLockBlock))
	require.NoError(t, err)
	assert.Equal(t, "next_open", lock.FillTiming)
	assert.Equal(t, 0.001, lock.SlippageRate)
	assert.Equal(t, 0.0003, lock.CommissionRate)
}

func TestDeriveLock_RequiresExplicitRates(t *testing.T) {
	// 费率同样不许补默认：零成本是一份声明，缺键不是。
	cases := map[string]string{
		"fill_timing: next_open\n  commission_rate: 0.0003": "backtest.slippage_rate",
		"fill_timing: next_open\n  slippage_rate: 0.001":    "backtest.commission_rate",
	}
	for block, wantKey := range cases {
		_, err := deriveFromYAML(t, lockYAML("lock_missing_rate", "cs_rank(close) > 0.8", "  "+block+"\n"))
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrLockDeclarationMissing))
		assert.Contains(t, err.Error(), wantKey)
	}
}

func TestDeriveLock_RejectsUnknownFillTiming(t *testing.T) {
	block := "  fill_timing: close\n  slippage_rate: 0.001\n  commission_rate: 0.0003\n"
	_, err := deriveFromYAML(t, lockYAML("lock_unknown_fill", "cs_rank(close) > 0.8", block))
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrLockDeclarationMissing))
	assert.Contains(t, err.Error(), "fill_timing")
	assert.Contains(t, err.Error(), "next_open")
	assert.Contains(t, err.Error(), "same_close")
}

func TestDeriveLock_FingerprintChainsStrategyVersionAndValues(t *testing.T) {
	base, err := deriveFromYAML(t, lockYAML("lock_chain", "cs_rank(close) > 0.8", fullLockBlock))
	require.NoError(t, err)
	again, err := deriveFromYAML(t, lockYAML("lock_chain", "cs_rank(close) > 0.8", fullLockBlock))
	require.NoError(t, err)
	assert.Equal(t, base.Fingerprint, again.Fingerprint, "同样产物必须得到同一指纹")
	assert.Len(t, base.Fingerprint, 64)

	// 只改锁值（策略内容一字未动）。
	changedLock := "  fill_timing: same_close\n  slippage_rate: 0.001\n  commission_rate: 0.0003\n"
	lockChanged, err := deriveFromYAML(t, lockYAML("lock_chain", "cs_rank(close) > 0.8", changedLock))
	require.NoError(t, err)
	assert.Equal(t, base.StrategyVersion, lockChanged.StrategyVersion, "只改锁值不该改变策略版本")
	assert.NotEqual(t, base.Fingerprint, lockChanged.Fingerprint,
		"锁值变了指纹必须跟着变 —— 否则 drift 闸门拿到的是一份假身份")

	// 只改策略内容（锁值不变）。
	exprChanged, err := deriveFromYAML(t, lockYAML("lock_chain", "cs_rank(close) > 0.9", fullLockBlock))
	require.NoError(t, err)
	assert.NotEqual(t, base.StrategyVersion, exprChanged.StrategyVersion, "策略内容变了版本必须变")
	assert.NotEqual(t, base.Fingerprint, exprChanged.Fingerprint, "指纹在版本之后，必须一并变化")
}

func TestDeriveLock_RejectsCodeConstructedConfig(t *testing.T) {
	// 代码里拼一份 Config 不等于「有策略产物」：没有 YAML 文本可审阅、可复算。
	cfg := &Config{}
	cfg.Backtest.FillTiming = "next_open"
	cfg.Backtest.SlippageRate = 0.001
	cfg.Backtest.CommissionRate = 0.0003
	_, err := DeriveLock(&ResolvedStrategy{RunName: RunStrategyName, Config: cfg})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrLockDeclarationMissing))
	assert.Contains(t, err.Error(), "不是从 YAML 文本解析出来")
}

func TestLockDeclaration_VerifyRejectsTamperedFingerprint(t *testing.T) {
	lock, err := deriveFromYAML(t, lockYAML("lock_verify", "cs_rank(close) > 0.8", fullLockBlock))
	require.NoError(t, err)
	require.NoError(t, lock.Verify(), "刚派生的锁必须自洽")

	tampered := *lock
	tampered.Fingerprint = strings.Repeat("0", 64)
	err = tampered.Verify()
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrLockFingerprintMismatch))

	tamperedRates := *lock
	tamperedRates.SlippageRate = 0.0
	require.Error(t, tamperedRates.Verify(), "改值但沿用旧指纹同样必须拒")
}

func TestGenerator_WritesFillTimingDeclaration(t *testing.T) {
	// 生成器必须把 fill_timing **写出来**（可见声明），而不是留给下游默认。
	gen := NewGenerator()
	i := &intent.Intent{
		StrategyName: "generated_lock",
		StrategyType: intent.StrategyTypeMomentum,
		Description:  "generated fill_timing declaration",
		Universe:     "csi300",
		Timeframe:    "1d",
	}
	out := gen.Generate(i)
	require.Contains(t, out, "fill_timing:")

	// 往返：生成物能被解析，并派生出完整的锁。
	lock, err := deriveFromYAML(t, out)
	require.NoError(t, err)
	assert.NotEmpty(t, lock.FillTiming)
	assert.NotEmpty(t, lock.Fingerprint)
}
