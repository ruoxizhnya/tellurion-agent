package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"tellurion-agent/pkg/ai/tools"
)

// DataSourceClient is a minimal HTTP client for the data-service
// (port :8081). It exists only to serve the DataFetch* tools — a
// future S7-P3-9 task may promote it to pkg/api/dataservice/ if more
// callers need it, but for now keeping it here avoids premature
// abstraction across packages.
//
// Concurrency: safe for concurrent use (the embedded *http.Client is
// goroutine-safe; baseURL / token are set once at construction).
type DataSourceClient struct {
	baseURL string
	token   string
	http    *http.Client
	// targets 是构造期从 baseURL 解析出的出网目标（协议/主机/端口）。
	// 运行期不变：工具能访问哪里是**装配事实**，不是调用参数。
	targets []tools.NetworkTarget
}

// DataSourceOption 配置 DataSourceClient（目前只有服务凭证一项）。
type DataSourceOption func(*DataSourceClient)

// WithServiceToken 让客户端以 `Authorization: Bearer <token>` 读 data-service。
//
// 为什么需要它：data-service 自鉴权三态落地后，读面（`/ohlcv/*`、`/stocks`、
// `/index/{code}/constituents`、`/api/v1/trading/calendar`）不再是匿名可达——
// 它们要求 `service|viewer|trader|admin` 之一。agent 是**无人干预**的调用方，
// 没有入站 JWT 可转发，只能用自己的服务身份（sub=service:agent）。
//
// 空 token = 不发 Authorization：这是本地 loopback 开放态（第 3 态）的既有
// 行为，保持不变——不因为「配了 token 能力」就把未配置的栈判成坏栈。
// 真鉴权栈下空 token 会以 401 显式失败（fail-closed，不静默降级）。
func WithServiceToken(token string) DataSourceOption {
	return func(c *DataSourceClient) { c.token = strings.TrimSpace(token) }
}

// NewDataSourceClient constructs a DataSourceClient for the given
// data-service base URL. If hc is nil, a default *http.Client with a
// 30s timeout is used. In production, pass the shared httpClient from
// cmd/analysis/main.go so outbound calls get observability + X-Request-ID.
func NewDataSourceClient(baseURL string, hc *http.Client, opts ...DataSourceOption) *DataSourceClient {
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	c := &DataSourceClient{baseURL: strings.TrimRight(baseURL, "/"), http: hc}
	// 出网声明取自 baseURL：data 工具只会访问这一个目标。baseURL 解析不出
	// 主机 ⇒ targets 为空，工具就「什么都没声明」，运行期一律被拒（fail-closed）。
	if u, err := url.Parse(c.baseURL); err == nil && u.Host != "" {
		c.targets = []tools.NetworkTarget{tools.TargetFromURL(u)}
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// NetworkTargets 返回本客户端的出网声明（构造期解析的结果，返回副本）。
func (c *DataSourceClient) NetworkTargets() []tools.NetworkTarget {
	return append([]tools.NetworkTarget(nil), c.targets...)
}

// doGet performs a GET request and decodes the JSON response into out.
// The response body is expected to be a JSON object; the caller passes
// the top-level key to extract (e.g. "ohlcv", "stock", "fundamentals").
func (c *DataSourceClient) doGet(ctx context.Context, path string, key string, out interface{}) error {
	url := c.baseURL + path
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return fmt.Errorf("data-service: create request: %w", err)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("data-service: request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("data-service: HTTP %d: %s", resp.StatusCode, string(body))
	}

	// The data-service wraps responses in {"<key>": <payload>}. Decode
	// the wrapper and then unmarshal the payload into out.
	var wrapper map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&wrapper); err != nil {
		return fmt.Errorf("data-service: decode response: %w", err)
	}
	payload, ok := wrapper[key]
	if !ok {
		// Response wasn't wrapped — try decoding the whole body directly.
		// Re-marshal wrapper to get a raw blob. This branch handles
		// endpoints that return the payload without a wrapper key.
		raw, err := json.Marshal(wrapper)
		if err != nil {
			return fmt.Errorf("data-service: unexpected response shape (no %q key)", key)
		}
		payload = raw
	}
	if err := json.Unmarshal(payload, out); err != nil {
		return fmt.Errorf("data-service: decode %q payload: %w", key, err)
	}
	return nil
}

// toYYYYMMDD converts a YYYY-MM-DD string to YYYYMMDD (the format
// data-service's OHLCV/fundamentals endpoints expect). Returns the
// input unchanged if parsing fails — the downstream 400 error will
// carry the diagnostic, and we avoid masking it with our own.
func toYYYYMMDD(s string) string {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return s
	}
	return t.Format("20060102")
}

// FetchOHLCV retrieves OHLCV records for a single symbol over a date range
// from the data-service. This is the same fetch logic that DataOHLCVTool
// uses inline, extracted as a public method so other tools (notably
// GetMarketRegimeTool, Hermes Phase 2.3) can reuse it without duplicating
// the endpoint path construction.
//
// Dates must be in YYYY-MM-DD format (they are converted to YYYYMMDD
// internally for the data-service). Returns the raw data-service response
// as a slice of generic maps — the same shape as DataOHLCVTool's output.
func (c *DataSourceClient) FetchOHLCV(ctx context.Context, symbol, startDate, endDate string) ([]map[string]interface{}, error) {
	path := fmt.Sprintf("/ohlcv/%s?start_date=%s&end_date=%s",
		symbol, toYYYYMMDD(startDate), toYYYYMMDD(endDate))
	var out []map[string]interface{}
	if err := c.doGet(ctx, path, "ohlcv", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// IndexConstituent 是 `/index/{code}/constituents` 的一行。
//
// 只声明 agent 真正要用的四个字段：symbol 进票池，in_date / out_date 用来
// 按回测区间筛时点成分（拿今天的成分当整段历史的票池就是生存偏差），
// index_code 用于错误信息点名是哪个指数。
type IndexConstituent struct {
	Symbol    string    `json:"symbol"`
	IndexCode string    `json:"index_code"`
	InDate    time.Time `json:"in_date"`
	OutDate   time.Time `json:"out_date"`
}

// FetchIndexConstituents 读取某个指数的**全量成分区间行**（含 in_date / out_date）。
//
// 这是 data 侧唯一的指数成分读面（tellurion-data `GET /index/{code}/constituents`）。
// 必须带 `?history=1`：不带时 data 只返回**当期快照**（今天仍生效的那一期），
// 已调出的票根本不出现 —— 拿它按区间筛票池等于把生存偏差写进回测。带 history=1
// 才返回 `[in_date, out_date)` 全量区间行，由调用方按回测区间自己筛时点成分。
func (c *DataSourceClient) FetchIndexConstituents(ctx context.Context, indexCode string) ([]IndexConstituent, error) {
	path := "/index/" + url.PathEscape(indexCode) + "/constituents?history=1"
	var out []IndexConstituent
	if err := c.doGet(ctx, path, "constituents", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ─── 交易日历（窗口可用 bar 数）─────────────────────────────────────────

// TradingCalendar 读取 [startDate, endDate] 内的交易日（`YYYY-MM-DD`）。
//
// 读面是 tellurion-data 的 `GET /api/v1/trading/calendar`，与成分股读取走
// **同一个 DataSourceClient 凭证通道**（配了 `data_service.token` 就带
// Authorization；空 token 不发头，仅在开放态可用）。返回值按日期保序，
// 长度就是该窗口内的交易 bar 数 —— 探索据此派生 lookback 上界
// （EXPLORE-LOOKBACK-BAR-BOUND）。
func (c *DataSourceClient) TradingCalendar(ctx context.Context, startDate, endDate string) ([]string, error) {
	path := "/api/v1/trading/calendar?start=" + url.QueryEscape(startDate) + "&end=" + url.QueryEscape(endDate)
	var days []string
	if err := c.doGet(ctx, path, "trading_days", &days); err != nil {
		return nil, err
	}
	return days, nil
}

// ─── DataOHLCVTool ────────────────────────────────────────────────────

// DataOHLCVTool fetches OHLCV candlestick data for a single symbol.
//
// Tool name: "data.ohlcv"
// Input: symbol, start_date, end_date (all required, YYYY-MM-DD)
// Output: []map[string]interface{} (the OHLCV records as JSON objects)
//
// The output is a slice of generic maps rather than []market.OHLCV to
// keep this package free of a pkg/domain dependency — the HTTP layer
// marshals it directly to JSON for the external agent, and the schema
// documents the fields.
type DataOHLCVTool struct {
	c *DataSourceClient
}

var _ tools.Tool = (*DataOHLCVTool)(nil)
var _ tools.NetworkDeclarer = (*DataOHLCVTool)(nil)

// NewDataOHLCVTool constructs a DataOHLCVTool backed by the given
// data-service client. Panics if c is nil.
func NewDataOHLCVTool(c *DataSourceClient) *DataOHLCVTool {
	if c == nil {
		panic("builtin: NewDataOHLCVTool called with nil DataSourceClient")
	}
	return &DataOHLCVTool{c: c}
}

func (t *DataOHLCVTool) Name() string { return "data.ohlcv" }

// DeclareNetwork 声明本工具的出网目标：构造期绑定的 data-service 地址。
func (t *DataOHLCVTool) DeclareNetwork() []tools.NetworkTarget { return t.c.NetworkTargets() }

func (t *DataOHLCVTool) Description() string {
	return "Fetch daily OHLCV (candlestick) data for a single stock symbol over a date range. Returns open/high/low/close/volume/turnover per trading day. Dates are inclusive."
}

func (t *DataOHLCVTool) Parameters() []tools.Parameter {
	return []tools.Parameter{
		{
			Name:        "symbol",
			Type:        "string",
			Description: "Stock symbol, e.g. '000001.SZ' or '600000.SH'.",
			Required:    true,
		},
		{
			Name:        "start_date",
			Type:        "string",
			Description: "Start date in YYYY-MM-DD format. Inclusive.",
			Required:    true,
		},
		{
			Name:        "end_date",
			Type:        "string",
			Description: "End date in YYYY-MM-DD format. Inclusive.",
			Required:    true,
		},
	}
}

func (t *DataOHLCVTool) OutputSchema() tools.OutputSchema {
	return tools.OutputSchema{
		Type:        "array",
		Description: "Array of daily OHLCV records, one per trading day in [start_date, end_date].",
		Fields: []tools.OutputField{
			{Name: "symbol", Type: "string", Description: "Stock symbol."},
			{Name: "date", Type: "string", Description: "Trading date (ISO 8601)."},
			{Name: "open", Type: "float", Description: "Open price."},
			{Name: "high", Type: "float", Description: "High price."},
			{Name: "low", Type: "float", Description: "Low price."},
			{Name: "close", Type: "float", Description: "Close price."},
			{Name: "volume", Type: "float", Description: "Volume (shares)."},
			{Name: "turnover", Type: "float", Description: "Turnover (CNY)."},
		},
	}
}

func (t *DataOHLCVTool) Execute(ctx context.Context, args map[string]interface{}) (interface{}, error) {
	symbol, err := requireString(args, "symbol")
	if err != nil {
		return nil, err
	}
	startDate, err := requireString(args, "start_date")
	if err != nil {
		return nil, err
	}
	endDate, err := requireString(args, "end_date")
	if err != nil {
		return nil, err
	}

	// data-service expects YYYYMMDD; we accept YYYY-MM-DD for
	// consistency with other tools and convert here.
	path := fmt.Sprintf("/ohlcv/%s?start_date=%s&end_date=%s",
		symbol, toYYYYMMDD(startDate), toYYYYMMDD(endDate))

	var out []map[string]interface{}
	if err := t.c.doGet(ctx, path, "ohlcv", &out); err != nil {
		return nil, fmt.Errorf("data.ohlcv: %w", err)
	}
	return out, nil
}

// ─── DataStocksTool ───────────────────────────────────────────────────

// DataStocksTool fetches stock metadata. With a symbol arg, returns a
// single stock; without, returns the full list.
//
// Tool name: "data.stocks"
// Input: symbol (optional)
// Output: []map[string]interface{} (always a slice for JSON uniformity)
type DataStocksTool struct {
	c *DataSourceClient
}

var _ tools.Tool = (*DataStocksTool)(nil)
var _ tools.NetworkDeclarer = (*DataStocksTool)(nil)

// NewDataStocksTool constructs a DataStocksTool. Panics if c is nil.
func NewDataStocksTool(c *DataSourceClient) *DataStocksTool {
	if c == nil {
		panic("builtin: NewDataStocksTool called with nil DataSourceClient")
	}
	return &DataStocksTool{c: c}
}

func (t *DataStocksTool) Name() string { return "data.stocks" }

// DeclareNetwork 声明本工具的出网目标：构造期绑定的 data-service 地址。
func (t *DataStocksTool) DeclareNetwork() []tools.NetworkTarget { return t.c.NetworkTargets() }

func (t *DataStocksTool) Description() string {
	return "Fetch stock metadata. If 'symbol' is provided, returns that single stock; otherwise returns the full stock list. Each record contains symbol, name, exchange, market, sector, market cap, and status."
}

func (t *DataStocksTool) Parameters() []tools.Parameter {
	return []tools.Parameter{
		{
			Name:        "symbol",
			Type:        "string",
			Description: "Optional stock symbol (e.g. '000001.SZ'). If omitted, all stocks are returned.",
			Required:    false,
		},
	}
}

func (t *DataStocksTool) OutputSchema() tools.OutputSchema {
	return tools.OutputSchema{
		Type:        "array",
		Description: "Array of stock records (one if symbol is given, all if omitted).",
		Fields: []tools.OutputField{
			{Name: "symbol", Type: "string", Description: "Stock symbol, e.g. '000001.SZ'."},
			{Name: "name", Type: "string", Description: "Chinese stock name."},
			{Name: "exchange", Type: "string", Description: "Exchange: 'SZ', 'SH', or 'BJ'."},
			{Name: "market", Type: "string", Description: "Market: 'A-share', 'US', etc."},
			{Name: "sector", Type: "string", Description: "Sector classification."},
			{Name: "status", Type: "string", Description: "'active', 'suspended', or 'delisted'."},
		},
	}
}

func (t *DataStocksTool) Execute(ctx context.Context, args map[string]interface{}) (interface{}, error) {
	symbol, err := optionalString(args, "symbol")
	if err != nil {
		return nil, err
	}

	var path string
	if symbol != "" {
		path = "/stocks/" + symbol
	} else {
		path = "/stocks"
	}

	var out []map[string]interface{}
	// The /stocks/:symbol endpoint returns a single object under
	// "stock"; the /stocks endpoint returns an array under "stocks".
	// We normalize: always return a slice.
	if symbol != "" {
		var single map[string]interface{}
		if err := t.c.doGet(ctx, path, "stock", &single); err != nil {
			return nil, fmt.Errorf("data.stocks: %w", err)
		}
		out = []map[string]interface{}{single}
	} else {
		if err := t.c.doGet(ctx, path, "stocks", &out); err != nil {
			return nil, fmt.Errorf("data.stocks: %w", err)
		}
	}
	return out, nil
}

// ─── DataFundamentalsTool ─────────────────────────────────────────────

// DataFundamentalsTool fetches fundamental data (PE/PB/ROE/etc.) for
// a single symbol. Date range is optional.
//
// Tool name: "data.fundamentals"
// Input: symbol (required), start_date (optional), end_date (optional)
// Output: []map[string]interface{}
type DataFundamentalsTool struct {
	c *DataSourceClient
}

var _ tools.Tool = (*DataFundamentalsTool)(nil)
var _ tools.NetworkDeclarer = (*DataFundamentalsTool)(nil)

// NewDataFundamentalsTool constructs a DataFundamentalsTool. Panics if c is nil.
func NewDataFundamentalsTool(c *DataSourceClient) *DataFundamentalsTool {
	if c == nil {
		panic("builtin: NewDataFundamentalsTool called with nil DataSourceClient")
	}
	return &DataFundamentalsTool{c: c}
}

func (t *DataFundamentalsTool) Name() string { return "data.fundamentals" }

// DeclareNetwork 声明本工具的出网目标：构造期绑定的 data-service 地址。
func (t *DataFundamentalsTool) DeclareNetwork() []tools.NetworkTarget { return t.c.NetworkTargets() }

func (t *DataFundamentalsTool) Description() string {
	return "Fetch fundamental data (PE, PB, ROE, ROA, margins, revenue, etc.) for a single stock. Optionally filter by date range; if omitted, returns the latest snapshot."
}

func (t *DataFundamentalsTool) Parameters() []tools.Parameter {
	return []tools.Parameter{
		{
			Name:        "symbol",
			Type:        "string",
			Description: "Stock symbol, e.g. '000001.SZ'.",
			Required:    true,
		},
		{
			Name:        "start_date",
			Type:        "string",
			Description: "Optional start date in YYYY-MM-DD format. If omitted, returns the latest fundamentals snapshot.",
			Required:    false,
		},
		{
			Name:        "end_date",
			Type:        "string",
			Description: "Optional end date in YYYY-MM-DD format.",
			Required:    false,
		},
	}
}

func (t *DataFundamentalsTool) OutputSchema() tools.OutputSchema {
	return tools.OutputSchema{
		Type:        "array",
		Description: "Array of fundamental records (one per reporting period in the date range, or a single record if no range given).",
		Fields: []tools.OutputField{
			{Name: "symbol", Type: "string", Description: "Stock symbol."},
			{Name: "date", Type: "string", Description: "Reporting date."},
			{Name: "pe", Type: "float", Description: "Price-to-Earnings ratio."},
			{Name: "pb", Type: "float", Description: "Price-to-Book ratio."},
			{Name: "roe", Type: "float", Description: "Return on Equity (%)."},
			{Name: "roa", Type: "float", Description: "Return on Assets (%)."},
			{Name: "revenue", Type: "float", Description: "Total revenue (CNY)."},
			{Name: "net_profit", Type: "float", Description: "Net profit (CNY)."},
		},
	}
}

func (t *DataFundamentalsTool) Execute(ctx context.Context, args map[string]interface{}) (interface{}, error) {
	symbol, err := requireString(args, "symbol")
	if err != nil {
		return nil, err
	}
	startDate, err := optionalString(args, "start_date")
	if err != nil {
		return nil, err
	}
	endDate, err := optionalString(args, "end_date")
	if err != nil {
		return nil, err
	}

	path := "/fundamentals/" + symbol
	if startDate != "" && endDate != "" {
		path += fmt.Sprintf("?start_date=%s&end_date=%s", toYYYYMMDD(startDate), toYYYYMMDD(endDate))
	}

	var out []map[string]interface{}
	// The fundamentals endpoint may return either a single object or
	// an array depending on whether a date range was given. Decode into
	// a slice to normalize — if the response is a single object, we
	// wrap it.
	var raw json.RawMessage
	if err := t.c.doGet(ctx, path, "fundamentals", &raw); err != nil {
		return nil, fmt.Errorf("data.fundamentals: %w", err)
	}
	// Try array first.
	if err := json.Unmarshal(raw, &out); err != nil {
		// Fall back to single object.
		var single map[string]interface{}
		if err2 := json.Unmarshal(raw, &single); err2 != nil {
			return nil, fmt.Errorf("data.fundamentals: decode payload: %w", err)
		}
		out = []map[string]interface{}{single}
	}
	return out, nil
}
