package client

// C6（2026-12-10）：活栈登记腿 —— 把「本仓的 Register 真的能在一台装了 TinyGo 的
// 资产服务上换来 artifact_hash」钉成可执行判据。
//
// 默认套件**不跑**：需要一台真资产服务（`STRATEGY_ASSET_LIVE_URL`）与真编译能力
// （`tellurion-strategy:Dockerfile.service`，见 core `C6`）。没设环境变量就 skip，
// 与 `openapi_contract_test.go` 的 `TELLURION_OPENAPI` 同口径：单仓 checkout 的
// 正常情况不该红。
//
// 判据只有三条，都是**服务端签发**的东西（本仓不自己算坐标）：
//   - strategy_id 非空（create 成功）；
//   - version_hash 非空（源码入库成功，长度 64）；
//   - artifact_hash 非空（build 走到 succeeded，且不是「succeeded 却无 hash」的违约）。
//
// 负向腿（toolchain 非法 ⇒ 400 unsupported_toolchain）不在这里做：那是资产服务的
// 契约，已由 strategy 仓自己的用例与 core C6 的 curl 证据覆盖；本仓只需证「真链路通」。

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// liveWasmSource 是 ABI v2（scalar 族）的最小合法 guest 源，形状与
// `pkg/ai/prompts.go` 的模板一致：只 import 五个 env 白名单函数中的四个，
// 导出 initialize / on_bar / finalize。它不做任何事（不 emit），因此既不需要
// 宿主区，也不会被 `scalar_host_region_absent` 诊断挡住。
const liveWasmSource = `package main

//go:wasmimport env get_bar2
func get_bar2(symbolIdx int32, tOffset int32, fieldID int32) float64

//go:wasmimport env get_series_len2
func get_series_len2(symbolIdx int32) int32

//go:wasmimport env get_symbol_count
func get_symbol_count() int32

//go:wasmexport initialize
func initialize(paramsPtr int32, paramsLen int32) int32 {
	return 0
}

//go:wasmexport on_bar
func on_bar(t int32) int64 {
	n := get_symbol_count()
	for i := int32(0); i < n; i++ {
		if get_series_len2(i) < 2 {
			continue
		}
	}
	return 0
}

//go:wasmexport finalize
func finalize() int64 {
	return 0
}

func main() {}
`

// TestLiveRegister_WasmCarrierGetsArtifactHash 走完整三步（create → source →
// build 轮询到终态），断言服务端为 wasm 载体签发了 artifact_hash。
func TestLiveRegister_WasmCarrierGetsArtifactHash(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("STRATEGY_ASSET_LIVE_URL"))
	if base == "" {
		t.Skip("STRATEGY_ASSET_LIVE_URL 未设置（单仓 / 默认套件的正常情况）；" +
			"活栈腿：STRATEGY_ASSET_LIVE_URL=http://localhost:8090 go test ./pkg/ai/client -run TestLiveRegister -count=1 -v")
	}

	c, err := NewStrategyAssetClient(StrategyAssetConfig{
		BaseURL:      base,
		Token:        strings.TrimSpace(os.Getenv("STRATEGY_ASSET_TOKEN")),
		Carrier:      AssetCarrierWASM,
		ABIVersion:   "on_bar/2",
		Scope:        "market",
		Entry:        "on_bar",
		Toolchain:    "tinygo 0.34.0",
		PollInterval: time.Second,
		PollTimeout:  3 * time.Minute,
	})
	require.NoError(t, err)

	ref, err := c.Register(context.Background(), liveWasmSource)
	require.NoError(t, err, "登记链路失败（create/source/build 任一步）；"+
		"安全检查：资产服务是否以 Dockerfile.service 起来（build 端点 503 compile_unavailable 即落差）")

	require.NotEmpty(t, ref.StrategyID, "create 未签出 strategy_id")
	require.Len(t, ref.VersionHash, 64, "version_hash 应为 64 位 hex")
	require.Len(t, ref.ArtifactHash, 64, "artifact_hash 应为 64 位 hex（succeeded 却无 hash 是服务端违约）")
	require.Equal(t, AssetCarrierWASM, ref.Carrier)

	t.Logf("live register ok: strategy_id=%s version_hash=%s artifact_hash=%s",
		ref.StrategyID, ref.VersionHash, ref.ArtifactHash)
}
