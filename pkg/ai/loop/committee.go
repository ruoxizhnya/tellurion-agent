package loop

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ruoxizhnya/tellurion-contracts/domain"
	"tellurion-agent/pkg/ai/debate"
	"tellurion-agent/pkg/ai/diag"
	"tellurion-agent/pkg/ai/validation"
)

// Committee 是交易委员会在本仓的接口面。
//
// 为什么是接口：控制器只负责把「本轮产出了什么」交出去（Docket），至于证据从哪
// 取、按什么规则表决，是装配层与 debate 包的职责。测试可以注入替身，生产装配
// `debate.Committee` —— 但**永远不许为空**：没有委员会就没有「通过」可言。
type Committee interface {
	// Convene 开会。返回 nil 结论是合法的兜底形态（会被判为「未开会」），
	// 但生产实现不应该走到那条路。
	Convene(d debate.Docket) *debate.Conclusion
}

// ErrCommitteeNotWired 是「这一轮没装配委员会」的分类哨兵。
//
// 它必须与「证据不足」分开：前者是装配缺陷（代码没接上），后者是产物缺陷
// （跑了但没有可回查的证据）。把两者混成一句「未通过」，装配缺陷就会伪装成
// 一次正常评审。
var ErrCommitteeNotWired = errors.New("loop: 交易委员会未装配")

// CommitteeNotWiredError 是未装配时的错误，带议题便于定位是哪一轮。
type CommitteeNotWiredError struct {
	Topic string
}

func (e *CommitteeNotWiredError) Error() string { return e.diagnose().Error() }

func (e *CommitteeNotWiredError) diagnose() *diag.Error {
	topic := strings.TrimSpace(e.Topic)
	if topic == "" {
		topic = "（未命名议题）"
	}
	// 未装配是平台配置的问题（装配处没接上），不是产物的问题：修法是去
	// 装配处把委员会接上，而不是让这一轮「再跑一次」。
	return diag.New(diag.OwnerPlatform, "loop.Run",
		fmt.Sprintf("字段 loop.Controller.committee（议题 %q）", topic),
		"交易委员会未装配，拒绝开跑：没有委员会就没有「通过」",
		"在装配处调用 WithCommittee(debate.Committee{})（NewExploreHandler 默认已装配），或按「未装配」返回 503，不要静默放行")
}

// Unwrap 同时交出三要素与分类哨兵，errors.Is(err, ErrCommitteeNotWired) 照旧可用。
func (e *CommitteeNotWiredError) Unwrap() []error {
	return []error{e.diagnose(), ErrCommitteeNotWired}
}

// buildDocket 把本轮的**产物**折成委员会案卷。
//
// 只收能回查的坐标：
//   - 回测引用要指向落库的实验行或 core 的回测作业 ID；
//   - 验证裁决要落在那行实验上（否则库里查不到，不能算证据）；
//   - 因子证据要能指回同一行（候选声明的指标随意图落库）。
//
// 拿不到的就不放，并在 Notes 里说清缺什么、为什么缺 —— 编造一条「参数估计」
// 冒充产物，比缺证据更糟。
func buildDocket(cfg Config, out *RunResult) debate.Docket {
	d := debate.Docket{Topic: cfg.Description}
	best := out.Best
	if best == nil {
		d.Notes = append(d.Notes, fmt.Sprintf(
			"本轮 %d 次尝试没有一次跑出有效回测结果（失败或无效运行），没有可评审的产物", len(out.Tries)))
		return d
	}

	var br *domain.BacktestResult
	if best.Result != nil {
		br = best.Result.BacktestResult
	}

	// --- 回测结果引用 ---
	switch {
	case best.Result != nil && strings.TrimSpace(best.Result.ID) != "":
		d.Backtest = &debate.Evidence{
			Source: debate.SourceBacktest,
			RefID:  "backtest:" + strings.TrimSpace(best.Result.ID),
			Digest: backtestDigest(cfg.RunID, best.Seq, best.ExperimentID, br),
		}
	case best.ExperimentID != 0:
		d.Backtest = &debate.Evidence{
			Source: debate.SourceBacktest,
			RefID:  fmt.Sprintf("experiment:%d", best.ExperimentID),
			Digest: backtestDigest(cfg.RunID, best.Seq, best.ExperimentID, br),
		}
	default:
		d.Notes = append(d.Notes,
			"回测结果没有可回查的坐标（实验行与回测作业 ID 都为空），不能当证据")
	}

	// --- 验证裁决引用 ---
	switch {
	case best.Verdict != nil && best.ExperimentID != 0:
		d.Validation = &debate.Evidence{
			Source: debate.SourceValidation,
			RefID:  fmt.Sprintf("verdict:experiment:%d", best.ExperimentID),
			Digest: verdictDigest(best.Verdict),
		}
	case best.Verdict != nil:
		d.Notes = append(d.Notes,
			"验证裁决没有随实验行落库（实验 ID 为 0），库里查不到，不能当证据")
	default:
		d.Notes = append(d.Notes, "最优尝试没有验证裁决（验证器未产出），统计/稳健/偏差结论缺席")
	}

	// --- 因子证据引用 ---
	var indicators []string
	if best.Result != nil && best.Result.Intent != nil {
		indicators = best.Result.Intent.Indicators
	}
	switch {
	case len(indicators) > 0 && best.ExperimentID != 0:
		d.Factors = append(d.Factors, debate.Evidence{
			Source: debate.SourceFactor,
			RefID:  fmt.Sprintf("experiment:%d#factors", best.ExperimentID),
			Digest: "indicators=" + strings.Join(indicators, ","),
		})
	case len(indicators) > 0:
		d.Notes = append(d.Notes,
			"候选声明了因子/指标，但实验行未落库，因子证据无法回查")
	default:
		d.Notes = append(d.Notes,
			"候选没有声明因子/指标（意图解析未抽到），因子席按缺席记")
	}

	return d
}

func backtestDigest(runID string, seq int, experimentID int64, br *domain.BacktestResult) string {
	parts := []string{fmt.Sprintf("run=%s", runID), fmt.Sprintf("seq=%d", seq)}
	if experimentID != 0 {
		parts = append(parts, fmt.Sprintf("experiment=%d", experimentID))
	}
	if br != nil {
		parts = append(parts,
			fmt.Sprintf("sharpe=%.3f", br.SharpeRatio),
			fmt.Sprintf("return=%.2f%%", br.TotalReturn*100),
			fmt.Sprintf("max_dd=%.2f%%", br.MaxDrawdown*100),
			fmt.Sprintf("periods=%d", len(br.PortfolioValues)),
		)
	}
	return strings.Join(parts, " ")
}

func verdictDigest(v *validation.Verdict) string {
	parts := []string{fmt.Sprintf("probability=%.3f", v.Probability)}
	if v.Weakest != "" {
		parts = append(parts, "weakest="+v.Weakest)
	}
	parts = append(parts, fmt.Sprintf("blocking=%d", v.Blocking))
	if len(v.Unassessed) > 0 {
		parts = append(parts, "unassessed="+strings.Join(v.Unassessed, ","))
	}
	return strings.Join(parts, " ")
}
