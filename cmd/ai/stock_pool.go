package main

// universe 里的指数别名 → 显式股票池。
//
// SVC-CORE-DATA-RETIRE 之后 core 只接受显式 `stock_pool`：`index_code` 展开
// 已随数据面退役，再发 `index_code` 只会换回 400。agent 侧因此要在出网前
// 把 `csi300` 这类人类写法变成真实成分股。
//
// 读面取自 data-service 的 `GET /index/{code}/constituents`（当前快照，带
// `in_date` / `out_date`）。**必须按回测区间筛**：拿今天的成分当整段历史的
// 票池就是生存偏差 —— 那种错误不会报错，只会让回测看起来更好。
//
// 解析不出来时一律报错：既不回落到 `index_code` 静默 400，也不拿一个
// 看起来合理的池子冒充（例如把 `all` 摊成当前上市列表）。

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"tellurion-agent/pkg/ai/tools"
	"tellurion-agent/pkg/ai/tools/builtin"
)

// indexConstituentSource 是 data 成分读面的窄接口。
// *builtin.DataSourceClient 满足它；单测注入假实现即可。
type indexConstituentSource interface {
	FetchIndexConstituents(ctx context.Context, indexCode string) ([]builtin.IndexConstituent, error)
}

// stockPoolIndexAliases 是「别名 → data 侧指数代码」的唯一一张表。
//
// 与 core 当年 `pkg/backtest/index_alias.go` 的口径一致，但这里不展开成分
// （展开是 data 的读面在做）。只收 data 真有成分数据的指数；表外的写法
// （包括 `all`）一律解析失败并点名报错，不做「看起来差不多」的猜测。
var stockPoolIndexAliases = map[string]string{
	"csi300": "000300.SH", "hs300": "000300.SH", "沪深300": "000300.SH", "000300.sh": "000300.SH",
	"csi500": "000905.SH", "zz500": "000905.SH", "中证500": "000905.SH", "000905.sh": "000905.SH",
	"csi800": "000906.SH", "zz800": "000906.SH", "中证800": "000906.SH", "000906.sh": "000906.SH",
	"csi1000": "000852.SH", "zz1000": "000852.SH", "中证1000": "000852.SH", "000852.sh": "000852.SH",
	"sse50": "000016.SH", "sz50": "000016.SH", "上证50": "000016.SH", "000016.sh": "000016.SH",
}

// supportedStockPoolAliases 是报错里给人看的可解析别名（排序后稳定）。
var supportedStockPoolAliases = []string{"csi300", "csi500", "csi800", "csi1000", "sse50"}

// StockPoolResolver 把 universe 解析成显式股票池。
type StockPoolResolver struct {
	src indexConstituentSource
}

// NewStockPoolResolver 构造解析器。nil source 是装配错误，fail loud ——
// 一个没有读面的解析器只会在运行期变成「解析失败但没人知道为什么」。
func NewStockPoolResolver(src indexConstituentSource) *StockPoolResolver {
	if src == nil {
		panic("cmd/ai: NewStockPoolResolver called with nil indexConstituentSource")
	}
	return &StockPoolResolver{src: src}
}

// NetworkTargets 返回解析器会打到的目标（data-service 读面）。
//
// 读面是接口注入的：实现方若报不出自己的目标，这里返回空——调用方的出网
// 声明就缺这一条，运行期会被闸门拒绝（fail-closed），而不是悄悄放行。
func (r *StockPoolResolver) NetworkTargets() []tools.NetworkTarget {
	if src, ok := r.src.(interface {
		NetworkTargets() []tools.NetworkTarget
	}); ok {
		return src.NetworkTargets()
	}
	return nil
}

// Resolve 返回本次回测应当提交的显式股票池。
//
//   - 显式个股列表：原样透传（调用方已经给了代码，不再猜测）。
//   - 单个指数别名：查 data 成分，按 [startDate, endDate] 筛时点成分。
//   - 解析不出来（`all`、未知别名、空成分、区间内无成分、读面报错）：
//     返回点名别名与区间的错误。**不会**回落到 index_code，也不会伪造池子。
func (r *StockPoolResolver) Resolve(ctx context.Context, universe []string, startDate, endDate string) ([]string, error) {
	tokens := normalizeUniverse(universe)
	alias, isAlias, err := classifyUniverse(tokens)
	if err != nil {
		return nil, err
	}
	if !isAlias {
		if len(tokens) == 0 {
			// parseUniverse 把 `all` 与空串都折成空列表。两者都没有可提交的
			// 票池，而 core 对空池只会回一个含糊的 invalid —— 在这里点名。
			return nil, fmt.Errorf("票池为空：universe=all（或未指定）没有对应的指数成分读面，"+
				"请显式给 stock_pool，或改用 %s", strings.Join(supportedStockPoolAliases, "/"))
		}
		return tokens, nil
	}

	code, ok := stockPoolIndexAliases[strings.ToLower(alias)]
	if !ok {
		return nil, fmt.Errorf("universe=%q 不在可解析的指数别名表内（支持 %s）；"+
			"请改给显式 stock_pool", alias, strings.Join(supportedStockPoolAliases, "/"))
	}

	start, end, err := parseBacktestRange(startDate, endDate)
	if err != nil {
		return nil, fmt.Errorf("universe=%q 无法解析成分：%w", alias, err)
	}

	rows, err := r.src.FetchIndexConstituents(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("universe=%q → %s 的成分读取失败: %w", alias, code, err)
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("universe=%q → %s：data 没有该指数的成分数据（不伪造票池）", alias, code)
	}

	pool := constituentsWithin(rows, start, end)
	if len(pool) == 0 {
		return nil, fmt.Errorf(
			"universe=%q → %s：区间 [%s, %s] 内没有可用的时点成分（data 只有 %s 起的快照）；"+
				"请把回测区间落在快照有效期内，或显式给 stock_pool",
			alias, code, startDate, endDate, earliestInDate(rows).Format("2006-01-02"))
	}
	return pool, nil
}

// normalizeDateRange 校验探索请求里的回测区间。
//
// 不传 = 用 YAML 默认区间；只给一头是调用错误（另一头没有合理默认值）。
// 这里只做形状/顺序校验，不替调用方补日期。
func normalizeDateRange(start, end string) (string, string, error) {
	start, end = strings.TrimSpace(start), strings.TrimSpace(end)
	if start == "" && end == "" {
		return "", "", nil
	}
	if start == "" || end == "" {
		return "", "", fmt.Errorf("回测区间必须同时给 start_date 与 end_date（start=%q end=%q）", start, end)
	}
	startT, err := time.Parse("2006-01-02", start)
	if err != nil {
		return "", "", fmt.Errorf("start_date %q 不是 YYYY-MM-DD", start)
	}
	endT, err := time.Parse("2006-01-02", end)
	if err != nil {
		return "", "", fmt.Errorf("end_date %q 不是 YYYY-MM-DD", end)
	}
	if endT.Before(startT) {
		return "", "", fmt.Errorf("end_date %s 早于 start_date %s", end, start)
	}
	return start, end, nil
}

// normalizeStockPool 校验探索请求里显式给的票池。
//
// 不传 = 走 universe 别名解析；传了就不能有空代码 —— 空代码会被 core 当成
// 一只不存在的股票，静默缩小票池。
func normalizeStockPool(pool []string) ([]string, error) {
	out := make([]string, 0, len(pool))
	for _, s := range pool {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil, fmt.Errorf("stock_pool 里有空代码：%v", pool)
		}
		out = append(out, s)
	}
	return out, nil
}

// normalizeUniverse 去掉空白项并 trim。
func normalizeUniverse(universe []string) []string {
	out := make([]string, 0, len(universe))
	for _, s := range universe {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// classifyUniverse 判断这串 universe 是「一个指数别名」还是「显式个股列表」。
//
// 混合列表（指数 + 个股）语义不明：既不展开也不当股票，直接报错 —— 猜错的
// 代价是静默跑在一个不相干的池子上。
func classifyUniverse(tokens []string) (alias string, isAlias bool, err error) {
	if len(tokens) == 1 {
		key := strings.ToLower(tokens[0])
		if _, ok := stockPoolIndexAliases[key]; ok {
			return tokens[0], true, nil
		}
		if key == "all" {
			// `all` 没有对应的指数成分读面：摊成「当前上市全表」是一次
			// 5000+ 只的伪票池，读面也没给过任何时点信息。
			return tokens[0], false, fmt.Errorf(
				"universe=%q 没有对应的指数成分读面（无时点成分可取）；请显式给 stock_pool，"+
					"或改用 %s", tokens[0], strings.Join(supportedStockPoolAliases, "/"))
		}
		if looksLikeIndexAlias(key) {
			return tokens[0], false, fmt.Errorf(
				"universe=%q 像指数但不在可解析别名表内（支持 %s）；请改给显式 stock_pool",
				tokens[0], strings.Join(supportedStockPoolAliases, "/"))
		}
		return "", false, nil
	}
	for _, t := range tokens {
		key := strings.ToLower(t)
		if _, ok := stockPoolIndexAliases[key]; ok || looksLikeIndexAlias(key) {
			return t, false, fmt.Errorf(
				"universe 混了指数别名 %q 与个股代码，语义不明；请只给指数别名或只给显式股票池", t)
		}
	}
	return "", false, nil
}

// looksLikeIndexAlias 识别「像指数但表里没有」的写法（csi/zz + 数字）。
func looksLikeIndexAlias(key string) bool {
	for _, prefix := range []string{"csi", "zz"} {
		if rest, ok := strings.CutPrefix(key, prefix); ok && rest != "" && allDigits(rest) {
			return true
		}
	}
	return false
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// parseBacktestRange 解析回测区间。区间缺失不是「用默认值」的理由 ——
// 没有区间就筛不出时点成分，必须报错。
func parseBacktestRange(startDate, endDate string) (time.Time, time.Time, error) {
	if startDate == "" || endDate == "" {
		return time.Time{}, time.Time{}, fmt.Errorf("缺少回测区间（start=%q end=%q）", startDate, endDate)
	}
	start, err := time.Parse("2006-01-02", startDate)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("start_date %q 不是 YYYY-MM-DD: %w", startDate, err)
	}
	end, err := time.Parse("2006-01-02", endDate)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("end_date %q 不是 YYYY-MM-DD: %w", endDate, err)
	}
	if end.Before(start) {
		return time.Time{}, time.Time{}, fmt.Errorf("end_date %s 早于 start_date %s", endDate, startDate)
	}
	return start, end, nil
}

// constituentsWithin 返回在 [start, end] 内有效过的成分股（去重、排序）。
//
// 判定沿用 in_date / out_date 的半开口径：in_date <= end 且（out_date 为空
// 或 out_date >= start）。零值 out_date 表示仍在成分内。
func constituentsWithin(rows []builtin.IndexConstituent, start, end time.Time) []string {
	seen := make(map[string]struct{}, len(rows))
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		if !row.InDate.IsZero() && row.InDate.After(end) {
			continue
		}
		if !row.OutDate.IsZero() && row.OutDate.Before(start) {
			continue
		}
		sym := strings.TrimSpace(row.Symbol)
		if sym == "" {
			continue
		}
		if _, dup := seen[sym]; dup {
			continue
		}
		seen[sym] = struct{}{}
		out = append(out, sym)
	}
	sort.Strings(out)
	return out
}

// earliestInDate 返回这批成分里最早的 in_date；没有有效值时退回零值。
func earliestInDate(rows []builtin.IndexConstituent) time.Time {
	var earliest time.Time
	for _, row := range rows {
		if row.InDate.IsZero() {
			continue
		}
		if earliest.IsZero() || row.InDate.Before(earliest) {
			earliest = row.InDate
		}
	}
	return earliest
}
