package yaml

// DD-09 ②：在执行面之前判定意图能否落成可执行策略。
//
// 执行载体只有表达式（core 的 expression_template）。custom 没有可推导的
// 默认表达式（defaultSignalExpression 返回 ok=false），所以「custom + 没有
// signal_expr」这件事在生成 YAML / 开回测之前就该判死，而不是等
// ResolveExpression 在 Stage 3 报一句执行者看不懂的错。

import (
	"errors"
	"fmt"
	"strings"

	"tellurion-agent/pkg/ai/intent"
)

// ErrCustomWithoutExpression 表示 custom 意图缺少可执行的表达式。
var ErrCustomWithoutExpression = errors.New("custom 需要 expression")

// CheckExecutable 在生成 YAML 之前判定意图是否可执行。
//
// 只有 custom 需要额外证据：其它意图类型都有确定性的默认信号表达式
// （defaultSignalExpression）。custom 只有显式给出 signal_expr 才算可执行。
func CheckExecutable(i *intent.Intent) error {
	if i == nil {
		return errors.New("yaml: CheckExecutable: intent 为空，无法生成可执行策略")
	}
	if i.StrategyType != intent.StrategyTypeCustom {
		return nil
	}
	for _, p := range i.Parameters {
		if p.Name != "signal_expr" {
			continue
		}
		if s, ok := p.Value.(string); ok && strings.TrimSpace(s) != "" {
			return nil
		}
	}
	return fmt.Errorf("%w：执行面只支持表达式类策略；请为 custom 补 expression（signal_expr），"+
		"或改用 expression 类意图（momentum / mean_reversion / trend_following / breakout / "+
		"multi_factor / value / quality）", ErrCustomWithoutExpression)
}
