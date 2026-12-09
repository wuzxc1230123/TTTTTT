package newapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// 站点级只读统计（平台数据看板的数据源）：/api/log/stat 与 /api/data/。
// new-api 把 /api/log/stat 的 channel=0 读作「无渠道过滤」，一次调用即全站
// 的 quota 汇总与 rpm/tpm；/api/data/ 按小时×模型聚合在站点侧 quota_data
// 表里，一行是一个模型在一个小时桶内的次数、token 与配额。窗口两端都是闭
// 区间，起点按整点对齐即可对齐桶。

// dataTimeout bounds the two aggregates: /api/data/ over a 29-day window is
// the heaviest read this client makes.
const dataTimeout = 60 * time.Second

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

// LogStat is /api/log/stat's answer: the summed consumed quota of the filter
// (consume logs only, type 2 — failures cost nothing) and the site's rpm/tpm.
type LogStat struct {
	Quota int64 `json:"quota"`
	Rpm   int   `json:"rpm"`
	Tpm   int   `json:"tpm"`
}

// logPath builds /api/log/stat's query for one channel filter.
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

// LogStat sums the consumed quota of a channel over the window — consume logs
// only (type 2), whatever the list filter says: failed requests cost nothing.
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

// QuotaDataRow is one hour×model row of the site's /api/data/: CreatedAt is
// the hour bucket's Unix seconds, the rest are that hour's sums.
type QuotaDataRow struct {
	CreatedAt           int64  `json:"created_at"`
	ModelName           string `json:"model_name"`
	Count               int64  `json:"count"`
	Quota               int64  `json:"quota"`
	TokenUsed           int64  `json:"token_used"`
	CacheReadTokens     int64  `json:"cache_read_tokens"`
	CacheCreationTokens int64  `json:"cache_creation_tokens"`
}

// QuotaData reads the site's hour×model usage rows over a closed window.
// The board asks for the last 29 days once per round; a site that predates
// /api/data/ errors here and the board rounds answer without its series.
func (c *Client) QuotaData(ctx context.Context, start, end int64) ([]QuotaDataRow, error) {
	path := fmt.Sprintf("/api/data/?start_timestamp=%d&end_timestamp=%d", start, end)
	env, err := c.doWithin(ctx, dataTimeout, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	var rows []QuotaDataRow
	if err := json.Unmarshal(env.Data, &rows); err != nil {
		return nil, fmt.Errorf("new-api GET /api/data/: unexpected data: %w", err)
	}
	return rows, nil
}

// SiteStatus reads the site's public /api/status: quota_per_unit converts
// the site's quota numbers into USD (sites may customize the unit), version
// is informational.
func (c *Client) SiteStatus(ctx context.Context) (quotaPerUnit float64, version string, err error) {
	env, err := c.do(ctx, http.MethodGet, "/api/status", nil)
	if err != nil {
		return 0, "", err
	}
	var data struct {
		QuotaPerUnit float64 `json:"quota_per_unit"`
		Version      string  `json:"version"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return 0, "", fmt.Errorf("new-api GET /api/status: unexpected data: %w", err)
	}
	return data.QuotaPerUnit, data.Version, nil
}
