package client

import (
	"context"
	"math"
	"testing"
)

// TestInitialCapitalContext_RoundTrip：ctx 声明的本金必须能原样读回，且
// 「没声明」与「声明了非正数」在读侧可分 —— 后者不能被当成 0 发给 core。
func TestInitialCapitalContext_RoundTrip(t *testing.T) {
	if _, ok := InitialCapitalFromContext(context.Background()); ok {
		t.Fatal("没声明时不得读出本金")
	}

	ctx := WithInitialCapitalInContext(context.Background(), 2_500_000)
	got, ok := InitialCapitalFromContext(ctx)
	if !ok || got != 2_500_000 {
		t.Fatalf("声明值必须原样读回：got %v ok=%v", got, ok)
	}
}

// TestInitialCapitalContext_RejectsNonPositive：0 / 负数 / NaN / Inf 一律等于
// 「没声明」。core 对 0 与未填都 400，但本包不替调用方把错值改写成默认 ——
// 只是不把它当声明值发出去。
func TestInitialCapitalContext_RejectsNonPositive(t *testing.T) {
	for name, v := range map[string]float64{
		"zero":     0,
		"negative": -1,
		"nan":      math.NaN(),
		"inf":      math.Inf(1),
	} {
		ctx := WithInitialCapitalInContext(context.Background(), v)
		if got, ok := InitialCapitalFromContext(ctx); ok {
			t.Errorf("%s 不应被当成声明值：got %v", name, got)
		}
	}
}
