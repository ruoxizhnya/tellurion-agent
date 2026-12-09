package client

// CORE-AI-GEN-WASM-CARRIER 切片 1：生成物形状 × 载体台阶的登记前校验。
//
// 判据：`go test ./pkg/ai/client -run 'TestValidateSourceForCarrier|TestStrategyAssetClient_ShapeMismatchSendsNoRequest' -v`。
//
// 为什么在客户端拦：形状不对的源码不可能被下游编译修正，只会在运行期变成
// 一份「有坐标但跑不起来」的资产。校验必须在**任何 HTTP 之前**（零请求）。

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateSourceForCarrier(t *testing.T) {
	const coreShaped = "package main\n\nimport \"tellurion/pkg/strategy\"\n\n" +
		"type s struct{}\n\nfunc (s) GenerateSignals() {}\n"

	tests := []struct {
		name    string
		carrier string
		entry   string
		source  string
		wantErr string // 空 = 期望通过
	}{
		{
			name:    "wasm：ABI 形状通过",
			carrier: AssetCarrierWASM,
			entry:   "on_bar",
			source:  wasmGuestSource,
		},
		{
			name:    "wasm：缺 on_bar 导出即拒（core strategy 形状）",
			carrier: AssetCarrierWASM,
			entry:   "on_bar",
			source:  coreShaped,
			wantErr: "//go:wasmexport on_bar",
		},
		{
			name:    "wasm：带 wasmexport 但 import core 也拒",
			carrier: AssetCarrierWASM,
			entry:   "on_bar",
			source: "package main\n\nimport \"tellurion/pkg/strategy\"\n\n" +
				"//go:wasmexport on_bar\nfunc on_bar(t int32) int64 { return 0 }\n",
			wantErr: "tellurion/pkg/strategy",
		},
		{
			name:    "wasm：空源码即拒",
			carrier: AssetCarrierWASM,
			entry:   "on_bar",
			source:  "  ",
			wantErr: "当前为空",
		},
		{
			name:    "dsl：表达式定义通过",
			carrier: AssetCarrierDSL,
			entry:   "on_bar",
			source:  dslSource,
		},
		{
			name:    "dsl：Go 源码即拒",
			carrier: AssetCarrierDSL,
			entry:   "on_bar",
			source:  wasmGuestSource,
			wantErr: "Go 是 wasm 台阶的源语言",
		},
		{
			name:    "so：AI 产物一律拒（ADR-024）",
			carrier: AssetCarrierSO,
			entry:   "on_bar",
			source:  "package main\n",
			wantErr: "plugin.Open",
		},
		{
			name:    "builtin：不接收 AI 源码",
			carrier: AssetCarrierBuiltin,
			entry:   "on_bar",
			source:  "package main\n",
			wantErr: "不接收 AI 生成源码",
		},
		{
			name:    "builtin：空源码通过（只指向已注册实现）",
			carrier: AssetCarrierBuiltin,
			entry:   "on_bar",
			source:  "",
		},
		{
			name:    "entry 缺省按 on_bar 校验",
			carrier: AssetCarrierWASM,
			entry:   "",
			source:  wasmGuestSource,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateSourceForCarrier(tt.carrier, tt.entry, tt.source)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrSourceCarrierMismatch),
				"必须可用 errors.Is 判定：got %v", err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

// 形状不符时一个请求都不许发：坐标不能先建出来再失败。
func TestStrategyAssetClient_ShapeMismatchSendsNoRequest(t *testing.T) {
	srv, fake := newFakeAssetService(t, nil)
	c, err := NewStrategyAssetClient(StrategyAssetConfig{
		BaseURL: srv.URL, Carrier: AssetCarrierDSL,
	})
	require.NoError(t, err)

	ref, err := c.Register(context.Background(), wasmGuestSource)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrSourceCarrierMismatch))
	assert.Empty(t, ref.StrategyID, "不得先建定义再失败")
	assert.Empty(t, fake.routes(), "形状不符必须在任何 HTTP 之前拦下")
}

// 反证：形状正确时照常走 dsl 两步（防止校验把整条腿拦死）。
func TestStrategyAssetClient_ShapeMatchStillRegisters(t *testing.T) {
	srv, fake := newFakeAssetService(t, nil)
	c, err := NewStrategyAssetClient(StrategyAssetConfig{
		BaseURL: srv.URL, Carrier: AssetCarrierDSL,
	})
	require.NoError(t, err)

	_, err = c.Register(context.Background(), dslSource)
	require.NoError(t, err)
	assert.Equal(t, []string{
		"POST /api/strategies",
		"PUT /api/strategies/stg-1/source",
	}, fake.routes())
}
