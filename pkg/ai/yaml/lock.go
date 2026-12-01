package yaml

// 锁定口径的**声明面**（V-40 · 候选 A：YAML 即策略产物）。
//
// 一条硬约束：`fill_timing` / `slippage_rate` / `commission_rate` 进 YAML 只是
// 入口，真正下发的是从策略产物**派生**出来的锁，并且带一枚指纹 ——
// 指纹覆盖「策略版本 ⊕ 三值」，与策略版本同一条 hash 链。于是：
//
//   - 有人改了 YAML 里的锁值，策略版本不变、指纹变 ⇒ 同一策略版本出现了第二份
//     口径，这是 drift，必须在出网之前拒掉（pipeline 的绑定闸门）；
//   - 有人只改了策略内容，版本与指纹一起变 ⇒ 那是新策略，不叫 drift。
//
// 另一条硬约束：**缺键不许补默认**。没写 `fill_timing` 就是没声明，本包直接
// 拒绝并点名 `backtest.fill_timing`，绝不替调用方挑一个「看起来合理」的口径。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"
	yamlv3 "gopkg.in/yaml.v3"

	"tellurion-agent/pkg/ai/diag"
)

// ErrLockDeclarationMissing 标记「策略产物没有声明完整的锁定口径」。
//
// 它与 core 的 `params_unlocked` 是两件事：请求根本没发出去，拒绝发生在本仓。
var ErrLockDeclarationMissing = errors.New("yaml: 策略产物未声明完整的锁定口径")

// ErrLockFingerprintMismatch 标记「这份锁的指纹与它自己的版本/取值对不上」。
//
// 指纹是锁的身份：它一旦可以被随手改写，drift 闸门就会拿一份伪造的旧指纹去
// 比对，锁静默失效。所以复算不一致时直接拒绝，而不是「按现值修好再放行」。
var ErrLockFingerprintMismatch = errors.New("yaml: 锁定声明的指纹与版本/取值不一致")

// LockDeclaration 是从策略产物派生出的锁定声明。
//
// 三值是 core `locked_params` 的 wire 内容；StrategyVersion / Fingerprint 是
// agent 侧的**身份**，进结果与实验记录，不进 wire（core 的锁定块严格三键，
// 多一个键会被 400 `locked_params_invalid` 打回）。
type LockDeclaration struct {
	FillTiming     string  `json:"fill_timing"`
	SlippageRate   float64 `json:"slippage_rate"`
	CommissionRate float64 `json:"commission_rate"`
	// StrategyVersion 是策略产物（提交给 core 的 strategy + strategy_params）的摘要。
	StrategyVersion string `json:"strategy_version"`
	// Fingerprint 覆盖 StrategyVersion 与三值，是这份锁在实验里的身份证。
	Fingerprint string `json:"fingerprint"`
}

// lockCanonical 是指纹的规范化输入。
//
// 它是**内部规范化形状**，不是 wire 契约：字段名只服务于「同一输入得到同一
// 字节序列」。调整它等于改指纹口径，历史结果的锁身份将无法复算。
type lockCanonical struct {
	StrategyVersion string  `json:"strategy_version"`
	FillTiming      string  `json:"fill_timing"`
	SlippageRate    float64 `json:"slippage_rate"`
	CommissionRate  float64 `json:"commission_rate"`
}

// strategyArtifact 是「策略版本」覆盖的内容：真正提交给 core 的那两样东西。
//
// 区间 / universe 不在其中：它们是一次运行的输入，不是策略身份。把输入的
// 变化算进版本，会让「换了窗口」看起来像「换了策略」，把真正的口径漂移淹没。
type strategyArtifact struct {
	Strategy string         `json:"strategy"`
	Params   map[string]any `json:"strategy_params"`
}

// StrategyVersion 返回策略产物的摘要。
func StrategyVersion(resolved *ResolvedStrategy) (string, error) {
	if resolved == nil {
		return "", diag.WithCause(diag.OwnerStrategy, "yaml.StrategyVersion",
			"策略产物（ResolvedStrategy）",
			"没有可计算版本号的策略产物（resolved 为 nil）",
			"先解析 YAML 得到策略产物，再计算版本；不要在缺产物时编一个版本号",
			ErrLockDeclarationMissing)
	}
	if strings.TrimSpace(resolved.RunName) == "" {
		return "", diag.WithCause(diag.OwnerStrategy, "yaml.StrategyVersion",
			"策略产物字段 strategy",
			"策略产物的执行名称为空，无法计算策略版本",
			"在策略产物里给出提交给 core 的 strategy（本仓应为 expression_template）",
			ErrLockDeclarationMissing)
	}
	return canonicalDigest(strategyArtifact{Strategy: resolved.RunName, Params: resolved.Params})
}

// DeriveLock 从策略产物派生锁定声明。
//
// 失败即「没有可下发的锁」：调用方必须**不发请求**并如实上报，不得在这里补
// 默认值 —— 补出来的锁会让 core 的闸门变成「和一份自述对账」。
func DeriveLock(resolved *ResolvedStrategy) (*LockDeclaration, error) {
	if resolved == nil || resolved.Config == nil {
		return nil, lockDeclarationError("策略产物（ResolvedStrategy）",
			"缺少已解析的 YAML 配置，无法派生锁定口径",
			"先解析策略 YAML 再派生锁；锁只能来自策略产物")
	}
	cfg := resolved.Config
	if !cfg.declared.parsed {
		return nil, lockDeclarationError("策略产物（ResolvedStrategy.Config）",
			"这份 Config 不是从 YAML 文本解析出来的，没有「策略产物」可绑定",
			"把策略经过 yaml.ParseConfig 解析后再派生锁，不要在代码里拼一份 Config 冒充产物")
	}

	issues := make([]string, 0, 3)
	fillTiming := ""
	switch {
	case !cfg.declared.fillTiming:
		issues = append(issues, "backtest.fill_timing（未声明）")
	case strings.TrimSpace(cfg.Backtest.FillTiming) == "":
		issues = append(issues, "backtest.fill_timing（声明为空值）")
	default:
		if !contracts.FillTiming(cfg.Backtest.FillTiming).Valid() {
			issues = append(issues, fmt.Sprintf(
				"backtest.fill_timing（取值 %q 不是已知成交口径，want %q 或 %q）",
				cfg.Backtest.FillTiming, contracts.FillTimingNextOpen, contracts.FillTimingSameClose))
		} else {
			fillTiming = cfg.Backtest.FillTiming
		}
	}

	if !cfg.declared.slippageRate {
		issues = append(issues, "backtest.slippage_rate（未声明）")
	} else if !isFinite(cfg.Backtest.SlippageRate) {
		issues = append(issues, fmt.Sprintf("backtest.slippage_rate（取值 %v 不是有限数值）", cfg.Backtest.SlippageRate))
	}
	if !cfg.declared.commissionRate {
		issues = append(issues, "backtest.commission_rate（未声明）")
	} else if !isFinite(cfg.Backtest.CommissionRate) {
		issues = append(issues, fmt.Sprintf("backtest.commission_rate（取值 %v 不是有限数值）", cfg.Backtest.CommissionRate))
	}

	if len(issues) > 0 {
		return nil, lockDeclarationError("策略产物 backtest 段的锁定口径",
			"未声明完整的锁定口径，缺 "+strings.Join(issues, "、"),
			"在策略 YAML 的 backtest 段显式写出 fill_timing / slippage_rate / commission_rate；"+
				"本仓不提供默认值，缺声明就不发回测请求")
	}

	version, err := StrategyVersion(resolved)
	if err != nil {
		return nil, err
	}
	fingerprint, err := canonicalDigest(lockCanonical{
		StrategyVersion: version,
		FillTiming:      fillTiming,
		SlippageRate:    cfg.Backtest.SlippageRate,
		CommissionRate:  cfg.Backtest.CommissionRate,
	})
	if err != nil {
		return nil, lockDeclarationError("策略产物的锁定口径",
			fmt.Sprintf("锁指纹无法规范化（%v）", err),
			"检查锁定取值是否是可 JSON 化的有限数值后重试")
	}

	return &LockDeclaration{
		FillTiming:      fillTiming,
		SlippageRate:    cfg.Backtest.SlippageRate,
		CommissionRate:  cfg.Backtest.CommissionRate,
		StrategyVersion: version,
		Fingerprint:     fingerprint,
	}, nil
}

// LockDeclarationValues 是一份锁声明（三键）的可传入形状。
//
// 用途只有一个：把调用方显式给的口径**写进策略产物**（见 ApplyLockDeclaration），
// 之后照常解析、派生、验指纹、过绑定台账 —— 它不是「绕开锁的快捷方式」。
// 探索请求用它做口径对照 / 漂移演练：改的仍然是 YAML 里的声明。
type LockDeclarationValues struct {
	FillTiming     string  `json:"fill_timing" yaml:"fill_timing"`
	SlippageRate   float64 `json:"slippage_rate" yaml:"slippage_rate"`
	CommissionRate float64 `json:"commission_rate" yaml:"commission_rate"`
}

// Validate 与 DeriveLock 的检查同口径：未知成交口径、非有限费率都不收。
func (v LockDeclarationValues) Validate() error {
	if !contracts.FillTiming(v.FillTiming).Valid() {
		return lockDeclarationError("锁定口径字段 fill_timing",
			fmt.Sprintf("取值 %q 不是已知成交口径", v.FillTiming),
			fmt.Sprintf("改成 %q 或 %q 后重试", contracts.FillTimingNextOpen, contracts.FillTimingSameClose))
	}
	if !isFinite(v.SlippageRate) || !isFinite(v.CommissionRate) {
		return lockDeclarationError("锁定口径费率",
			"slippage_rate / commission_rate 必须是有限数值",
			"给出有限的费率声明后重试；本仓不接受 NaN / Inf")
	}
	return nil
}

// ApplyLockDeclaration 把一份显式声明写进策略 YAML 的 backtest 段。
//
// 声明写的是**产物本身**（返回的 YAML 就是新的策略产物），下游仍然走
// ParseConfig → DeriveLock → 指纹 → 绑定台账。因此「显式覆盖」不会让锁失效，
// 反而会正常触发 drift —— 这正是漂移演练需要的入口。
func ApplyLockDeclaration(yamlStr string, v LockDeclarationValues) (string, error) {
	if err := v.Validate(); err != nil {
		return "", err
	}
	cfg, err := ParseConfig(yamlStr)
	if err != nil {
		return "", err
	}
	cfg.Backtest.FillTiming = v.FillTiming
	cfg.Backtest.SlippageRate = v.SlippageRate
	cfg.Backtest.CommissionRate = v.CommissionRate
	out, err := yamlv3.Marshal(cfg)
	if err != nil {
		return "", fmt.Errorf("yaml: ApplyLockDeclaration: 重新序列化策略产物失败: %w", err)
	}
	return string(out), nil
}

// Verify 复算指纹：声明一旦被记录，就不能再被「补一笔」。
//
// 用途是防止记录里的 Fingerprint 与三值/版本脱钩 —— 那会让 drift 闸门拿一份
// 伪造的旧指纹去比，锁就静默失效了。
func (l LockDeclaration) Verify() error {
	if strings.TrimSpace(l.StrategyVersion) == "" || strings.TrimSpace(l.Fingerprint) == "" {
		return lockDeclarationError("锁定声明",
			"缺少策略版本或指纹，无法验证这份锁",
			"重新从策略产物派生锁；不要手写 LockDeclaration")
	}
	expected, err := canonicalDigest(lockCanonical{
		StrategyVersion: l.StrategyVersion,
		FillTiming:      l.FillTiming,
		SlippageRate:    l.SlippageRate,
		CommissionRate:  l.CommissionRate,
	})
	if err != nil {
		return lockDeclarationError("锁定声明",
			fmt.Sprintf("锁指纹无法复算（%v）", err),
			"重新从策略产物派生锁")
	}
	if expected != l.Fingerprint {
		return diag.WithCause(diag.OwnerPlatform, "yaml.LockDeclaration.Verify",
			"字段 LockDeclaration.Fingerprint",
			"指纹与策略版本/锁定值不一致：这份锁不是从当前产物派生出来的",
			"丢弃这份声明，重新从策略产物派生锁后再下发",
			ErrLockFingerprintMismatch)
	}
	return nil
}

// isFinite 是锁定数值的唯一口径：NaN / ±Inf 不是一份声明。
func isFinite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// canonicalDigest 返回 v 的规范化 JSON 的 SHA-256。
//
// encoding/json 对 map 键排序，因此同一份内容必然得到同一摘要；不可 JSON 化的
// 值返回错误 —— 指纹不接受「差不多」的输入。
func canonicalDigest(v interface{}) (string, error) {
	payload, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

func lockDeclarationError(subject, problem, remedy string) error {
	return diag.WithCause(diag.OwnerStrategy, "yaml.DeriveLock",
		subject, problem, remedy, ErrLockDeclarationMissing)
}
