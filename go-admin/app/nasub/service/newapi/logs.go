package newapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// 按需的渠道请求日志查询（「实时账单」页）：站点管理 API 的 /api/log/。
// 日志不落库（设计文档 D6：站点无数据库连接），页面每次查询实时读取，
// 窗口由服务层钳制（单次 ≤24h，回溯 ≤7 天）。

// LogQuery is one log search: Start/End are Unix seconds (End 0 = now),
// Type is new-api's log type (0 = all, 2 = consume), Page is from 1.
type LogQuery struct {
	Type      int
	Start     int64
	End       int64
	ModelName string
	Page      int
	PageSize  int
}

// LogEntry is one row of new-api's log as /api/log/ answers it. Other is the
// site's free-form JSON; Logs parses the part the bill page reads into Extra.
type LogEntry struct {
	Id               int64    `json:"id"`
	CreatedAt        int64    `json:"created_at"`
	Type             int      `json:"type"`
	Content          string   `json:"content"`
	TokenName        string   `json:"token_name"`
	ModelName        string   `json:"model_name"`
	Quota            int64    `json:"quota"`
	PromptTokens     int      `json:"prompt_tokens"`
	CompletionTokens int      `json:"completion_tokens"`
	UseTime          int      `json:"use_time"`
	IsStream         bool     `json:"is_stream"`
	Other            string   `json:"other"`
	Extra            LogExtra `json:"-"` // parsed from Other by Logs
}

// LogExtra is the part of a log's other JSON the bill page reads: cache token
// counts (new-api writes them only when non-zero) and the first-response time
// in milliseconds.
type LogExtra struct {
	CacheTokens         float64 `json:"cache_tokens"`
	CacheCreationTokens float64 `json:"cache_creation_tokens"`
	FRTMs               float64 `json:"frt"`
}

// LogsPage is one page of logs and how many the whole filter holds.
type LogsPage struct {
	Items []LogEntry
	Total int64
}

// LogStat is /api/log/stat's answer: the summed consumed quota of the filter
// (consume logs only, type 2 — failures cost nothing) and the site's rpm/tpm.
type LogStat struct {
	Quota int64 `json:"quota"`
	Rpm   int   `json:"rpm"`
	Tpm   int   `json:"tpm"`
}

// logPath builds /api/log/'s query: every filter the site's own log page
// takes for one channel.
func logPath(path string, channelID int, q LogQuery) string {
	p := fmt.Sprintf("%s?start_timestamp=%d&end_timestamp=%d&channel=%d", path, q.Start, q.End, channelID)
	if q.Type != 0 {
		p += fmt.Sprintf("&type=%d", q.Type)
	}
	if q.ModelName != "" {
		p += "&model_name=" + url.QueryEscape(q.ModelName)
	}
	return p
}

// parseLogExtra decodes a log's other JSON; a shape without the keys (or a
// non-JSON legacy value) decodes to zeros, which the page omits.
func parseLogExtra(raw string) LogExtra {
	var e LogExtra
	_ = json.Unmarshal([]byte(raw), &e)
	return e
}

// clampPage guards the paging numbers: a page below 1 or a size out of the
// 1–100 band would be read as new-api defaults anyway; say what we mean.
func clampPage(q LogQuery) (int, int) {
	page := q.Page
	if page < 1 {
		page = 1
	}
	size := q.PageSize
	if size < 1 || size > 100 {
		size = 20
	}
	return page, size
}

// Logs returns one page of a channel's logs, newest first, and how many the
// whole filter holds. Failure contents can quote upstream text; the keys in
// them are masked before the answer leaves this package.
func (c *Client) Logs(ctx context.Context, channelID int, q LogQuery) (LogsPage, error) {
	page, size := clampPage(q)
	path := logPath("/api/log/", channelID, q) + fmt.Sprintf("&p=%d&page_size=%d", page, size)
	env, err := c.doWithin(ctx, dataTimeout, http.MethodGet, path, nil)
	if err != nil {
		return LogsPage{}, err
	}
	var data struct {
		Items []LogEntry `json:"items"`
		Total int64      `json:"total"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return LogsPage{}, fmt.Errorf("new-api GET /api/log/: unexpected data: %w", err)
	}
	for i := range data.Items {
		data.Items[i].Content = MaskKeys(data.Items[i].Content)
		data.Items[i].Extra = parseLogExtra(data.Items[i].Other)
	}
	return LogsPage{Items: data.Items, Total: data.Total}, nil
}

// LogStat sums the consumed quota of a channel over the window — consume logs
// only (type 2), whatever the list filter says: the bill page's 消耗（估算）
// never counts failed requests.
func (c *Client) LogStat(ctx context.Context, channelID int, q LogQuery) (LogStat, error) {
	stat := q
	stat.Type = 2
	path := logPath("/api/log/stat", channelID, stat)
	env, err := c.doWithin(ctx, dataTimeout, http.MethodGet, path, nil)
	if err != nil {
		return LogStat{}, err
	}
	var s LogStat
	if err := json.Unmarshal(env.Data, &s); err != nil {
		return LogStat{}, fmt.Errorf("new-api GET /api/log/stat: unexpected data: %w", err)
	}
	return s, nil
}

// SiteStat is LogStat over the whole site: new-api reads channel=0 as "no
// channel filter" (GetLogsStat parses the query and errors to zero), so one
// call answers the site's quota-sum, rpm and tpm — the platform board's
// per-site fetch.
func (c *Client) SiteStat(ctx context.Context, q LogQuery) (LogStat, error) {
	return c.LogStat(ctx, 0, q)
}
