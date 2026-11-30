package ai

// 单价表必须覆盖实际在跑的模型。
//
// 缺失条目会静默回落到 gpt-4o-mini（0.00015/0.0006 每 1K），而当前实际在跑
// 的 deepseek-v4.1-flash（Ark 高峰价）约 1.9 倍 —— 漏一条，日闸（默认 $5/日）
// 就少算近一半，等到撞闸时已经花超了。
//
// 特别要钉的是**键名**：AI_MODEL 实际传的是小写连字符的 Model Name
// `deepseek-v4.1-flash`，展示名 `DeepSeek-V4.1-Flash` 只是别名。键对不上
// 时 Cost() 不报错、直接回落，这是最隐蔽的一种失效。

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCostTable_DeepSeekV41Flash(t *testing.T) {
	tb := NewCostTable()

	// Ark 高峰价 2 元/百万输入、8 元/百万输出，按 7.1 CNY/USD 折算并向上取整。
	// 运行时的键（AI_MODEL 原值）与展示名别名必须同价。
	for _, model := range []string{"deepseek-v4.1-flash", "DeepSeek-V4.1-Flash"} {
		c := tb.Cost(model)
		assert.InDeltaf(t, 0.000282, c.InputPer1K, 1e-9, "%s 输入单价", model)
		assert.InDeltaf(t, 0.001127, c.OutputPer1K, 1e-9, "%s 输出单价", model)
	}

	// 1M 输入 + 1M 输出 = $1.409，而不是回落 gpt-4o-mini 的 $0.75。
	got := tb.Calculate("deepseek-v4.1-flash", 1_000_000, 1_000_000)
	assert.InDelta(t, 1.409, got, 1e-9, "日闸按这个数扣，低估近一半就等于闸门失效")
}

func TestCostTable_MiniMaxM3(t *testing.T) {
	c := NewCostTable().Cost("MiniMax-M3")

	// ≤512k 输入永久五折：$0.30/M 输入、$1.20/M 输出。
	assert.InDelta(t, 0.0003, c.InputPer1K, 1e-9)
	assert.InDelta(t, 0.0012, c.OutputPer1K, 1e-9)
}

func TestCostTable_ConfiguredModelsDoNotUseFallback(t *testing.T) {
	tb := NewCostTable()
	fallback := tb.Cost("definitely-not-a-real-model-xyz")
	for _, model := range []string{"deepseek-v4.1-flash", "DeepSeek-V4.1-Flash", "MiniMax-M3"} {
		assert.NotEqual(t, fallback, tb.Cost(model), "%s 必须有自己的单价，不能回落", model)
	}
}
