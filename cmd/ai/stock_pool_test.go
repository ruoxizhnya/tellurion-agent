package main

// universe 别名解析的验收：`csi300` 这类写法必须在出网前换成**按时点筛过的**
// 显式成分股；解析不出来时必须点名报错，绝不回落 index_code、也不伪造票池。
//
// 时间语义是这里的重点：data 的成分读面带 in_date / out_date，拿今天的成分
// 当整段历史的票池就是生存偏差 —— 那种错误不报错，只会让回测悄悄好看。

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"tellurion-agent/pkg/ai/tools/builtin"
)

// fakeConstituentSource 记录被查的指数代码，并按预设返回。
type fakeConstituentSource struct {
	rows  map[string][]builtin.IndexConstituent
	err   error
	calls []string
}

func (f *fakeConstituentSource) FetchIndexConstituents(_ context.Context, indexCode string) ([]builtin.IndexConstituent, error) {
	f.calls = append(f.calls, indexCode)
	if f.err != nil {
		return nil, f.err
	}
	return f.rows[indexCode], nil
}

func mustDate(t *testing.T, s string) time.Time {
	t.Helper()
	if s == "" {
		return time.Time{}
	}
	d, err := time.Parse("2006-01-02", s)
	require.NoError(t, err)
	return d
}

func constituent(t *testing.T, symbol, in, out string) builtin.IndexConstituent {
	t.Helper()
	return builtin.IndexConstituent{
		Symbol:    symbol,
		IndexCode: "000300.SH",
		InDate:    mustDate(t, in),
		OutDate:   mustDate(t, out),
	}
}

func TestStockPoolResolver_ResolvesAliasToPITConstituents(t *testing.T) {
	src := &fakeConstituentSource{rows: map[string][]builtin.IndexConstituent{
		"000300.SH": {
			constituent(t, "600000.SH", "2026-10-30", ""),
			constituent(t, "000001.SZ", "2026-10-30", ""),
			constituent(t, "300750.SZ", "2026-10-30", ""),
			// 快照之后才纳入的：回测区间内还不是成分，不得进池。
			constituent(t, "688111.SH", "2026-12-01", ""),
			// 区间开始前就调出了：同理会造成未来函数。
			constituent(t, "601398.SH", "2026-01-01", "2026-10-01"),
		},
	}}
	r := NewStockPoolResolver(src)

	pool, err := r.Resolve(context.Background(), []string{"csi300"}, "2026-10-30", "2026-11-13")
	require.NoError(t, err)

	assert.Equal(t, []string{"000001.SZ", "300750.SZ", "600000.SH"}, pool,
		"只保留区间内有效过的成分，且结果按代码排序")
	assert.Equal(t, []string{"000300.SH"}, src.calls, "csi300 必须翻成 data 的指数代码")
}

func TestStockPoolResolver_AliasVariants(t *testing.T) {
	cases := []struct {
		in   string
		code string
	}{
		{"csi300", "000300.SH"},
		{"CSI300", "000300.SH"},
		{"沪深300", "000300.SH"},
		{"000300.SH", "000300.SH"},
		{"csi500", "000905.SH"},
		{"中证500", "000905.SH"},
		{"csi800", "000906.SH"},
		{"csi1000", "000852.SH"},
		{"sse50", "000016.SH"},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			src := &fakeConstituentSource{rows: map[string][]builtin.IndexConstituent{
				tc.code: {constituent(t, "600000.SH", "2026-10-30", "")},
			}}
			pool, err := NewStockPoolResolver(src).Resolve(
				context.Background(), []string{" " + tc.in + " "}, "2026-10-30", "2026-11-13")
			require.NoError(t, err)
			assert.Equal(t, []string{"600000.SH"}, pool)
			assert.Equal(t, []string{tc.code}, src.calls)
		})
	}
}

func TestStockPoolResolver_UnknownAliasFailsLoud(t *testing.T) {
	src := &fakeConstituentSource{}
	_, err := NewStockPoolResolver(src).Resolve(context.Background(), []string{"csi2000"}, "2026-10-30", "2026-11-13")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "csi2000", "报错必须点名解析不出来的别名")
	assert.Contains(t, err.Error(), "csi300", "报错要给出可解析的别名")
	assert.Empty(t, src.calls, "未知别名不必去打扰 data")
}

func TestStockPoolResolver_AllFailsLoud(t *testing.T) {
	src := &fakeConstituentSource{}
	_, err := NewStockPoolResolver(src).Resolve(context.Background(), []string{"all"}, "2026-10-30", "2026-11-13")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "all")
	assert.Contains(t, err.Error(), "stock_pool", "要告诉调用方改用显式票池")
	assert.Empty(t, src.calls)
}

func TestStockPoolResolver_EmptyPoolFailsLoud(t *testing.T) {
	_, err := NewStockPoolResolver(&fakeConstituentSource{}).
		Resolve(context.Background(), nil, "2026-10-30", "2026-11-13")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "票池为空")
}

func TestStockPoolResolver_EmptyConstituentsFailsLoud(t *testing.T) {
	src := &fakeConstituentSource{rows: map[string][]builtin.IndexConstituent{"000300.SH": nil}}
	_, err := NewStockPoolResolver(src).Resolve(context.Background(), []string{"csi300"}, "2026-10-30", "2026-11-13")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "000300.SH")
	assert.NotContains(t, err.Error(), "index_code", "不得把「解析失败」退回成 index_code 口径")
}

func TestStockPoolResolver_NoOverlapInRangeFailsLoud(t *testing.T) {
	src := &fakeConstituentSource{rows: map[string][]builtin.IndexConstituent{
		"000300.SH": {constituent(t, "600000.SH", "2026-10-30", "")},
	}}
	_, err := NewStockPoolResolver(src).Resolve(context.Background(), []string{"csi300"}, "2022-01-01", "2024-01-01")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "2022-01-01")
	assert.Contains(t, err.Error(), "2024-01-01")
	assert.Contains(t, err.Error(), "2026-10-30", "要点名快照起点，否则调用方不知道该把区间放到哪")
}

func TestStockPoolResolver_SourceErrorIsWrapped(t *testing.T) {
	src := &fakeConstituentSource{err: errors.New("connection refused")}
	_, err := NewStockPoolResolver(src).Resolve(context.Background(), []string{"csi300"}, "2026-10-30", "2026-11-13")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "csi300")
	assert.Contains(t, err.Error(), "connection refused", "底层原因要保留")
}

func TestStockPoolResolver_ExplicitPoolPassesThrough(t *testing.T) {
	src := &fakeConstituentSource{}
	pool, err := NewStockPoolResolver(src).Resolve(
		context.Background(), []string{"600519.SH", " 000001.SZ "}, "2026-10-30", "2026-11-13")
	require.NoError(t, err)
	assert.Equal(t, []string{"600519.SH", "000001.SZ"}, pool)
	assert.Empty(t, src.calls, "显式个股列表不该查成分读面")
}

func TestStockPoolResolver_MixedListFailsLoud(t *testing.T) {
	_, err := NewStockPoolResolver(&fakeConstituentSource{}).
		Resolve(context.Background(), []string{"csi300", "600519.SH"}, "2026-10-30", "2026-11-13")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "csi300")
}

func TestStockPoolResolver_BadRangeFailsLoud(t *testing.T) {
	src := &fakeConstituentSource{rows: map[string][]builtin.IndexConstituent{
		"000300.SH": {constituent(t, "600000.SH", "2026-10-30", "")},
	}}
	for _, tc := range []struct{ start, end string }{
		{"", "2026-11-13"},
		{"2026-10-30", ""},
		{"2026/10/30", "2026-11-13"},
		{"2026-11-13", "2026-10-30"},
	} {
		_, err := NewStockPoolResolver(src).Resolve(context.Background(), []string{"csi300"}, tc.start, tc.end)
		require.Error(t, err, "区间非法必须报错: %+v", tc)
	}
}

func TestNormalizeDateRange(t *testing.T) {
	start, end, err := normalizeDateRange("  ", "")
	require.NoError(t, err)
	assert.Empty(t, start)
	assert.Empty(t, end)

	start, end, err = normalizeDateRange("2026-10-30", "2026-11-13")
	require.NoError(t, err)
	assert.Equal(t, "2026-10-30", start)
	assert.Equal(t, "2026-11-13", end)

	_, _, err = normalizeDateRange("2026-10-30", "")
	require.Error(t, err)

	_, _, err = normalizeDateRange("2026-11-13", "2026-10-30")
	require.Error(t, err)
}

func TestNormalizeStockPool(t *testing.T) {
	pool, err := normalizeStockPool(nil)
	require.NoError(t, err)
	assert.Empty(t, pool)

	pool, err = normalizeStockPool([]string{" 600519.SH ", "000001.SZ"})
	require.NoError(t, err)
	assert.Equal(t, []string{"600519.SH", "000001.SZ"}, pool)

	_, err = normalizeStockPool([]string{"600519.SH", " "})
	require.Error(t, err, "空代码必须报错，不能被静默忽略")
}
