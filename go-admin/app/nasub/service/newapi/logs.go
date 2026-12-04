package newapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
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

// LogTailPage is one page of the consume-log tail: the channel ids seen on it
// (duplicates possible — a busy channel logs many requests), RawCount (number
// of log rows returned BEFORE dropping channel==0 rows — the true short-page
// test), the oldest log's second of the page, and how many logs the whole
// window holds. Newest first.
type LogTailPage struct {
	ChannelIDs []int
	RawCount   int
	Oldest     int64
	Total      int64
}

// LogTailPage reads one page of the consume logs of [start, end] — the admin
// list with no channel filter, type 2 only (spend moves a channel's
// used_quota, failures cost nothing). The channel ids on those logs are the
// change feed of the worker's targeted refresh: a channel that spent since
// the last cursor is a channel whose cached row is stale. page from 1.
func (c *Client) LogTailPage(ctx context.Context, start, end int64, page int) (LogTailPage, error) {
	if page < 1 {
		page = 1
	}
	path := fmt.Sprintf("/api/log/?p=%d&page_size=100&type=2&start_timestamp=%d&end_timestamp=%d", page, start, end)
	env, err := c.doWithin(ctx, dataTimeout, http.MethodGet, path, nil)
	if err != nil {
		return LogTailPage{}, err
	}
	var data struct {
		Items []struct {
			Channel   int   `json:"channel"`
			CreatedAt int64 `json:"created_at"`
		} `json:"items"`
		Total int64 `json:"total"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return LogTailPage{}, fmt.Errorf("new-api GET /api/log/: unexpected data: %w", err)
	}
	out := LogTailPage{ChannelIDs: make([]int, 0, len(data.Items)), RawCount: len(data.Items), Total: data.Total}
	for _, it := range data.Items {
		if it.Channel != 0 {
			out.ChannelIDs = append(out.ChannelIDs, it.Channel)
		}
		// Newest first: the last item is the oldest, but take the minimum in
		// case the order ever ties on created_at.
		if it.CreatedAt > 0 && (out.Oldest == 0 || it.CreatedAt < out.Oldest) {
			out.Oldest = it.CreatedAt
		}
	}
	return out, nil
}

// ErrExportUnsupported indicates the upstream deployment does not expose
// /api/log/export or denies the current role access to it (403/404/405),
// signaling the worker to fall back cleanly to LogTailPage without error spam.
var ErrExportUnsupported = errors.New("new-api log export unsupported")

// LogDelta summarizes consume logs streamed for one channel within a window.
type LogDelta struct {
	ChannelID int
	QuotaSum  int64
	Count     int
	Newest    int64
}

// ExportConsumeLogs streams consume logs (type=2) in [start, end] via
// GET /api/log/export (one NDJSON line per log, single GA rate-limit call, no
// 100-row pagination or 3000-row cap) and aggregates them per channel_id.
func (c *Client) ExportConsumeLogs(ctx context.Context, start, end int64) ([]LogDelta, error) {
	deltas, err := c.exportConsumeLogsOnce(ctx, start, end)
	if err != nil && c.loginMode && strings.Contains(err.Error(), "HTTP 401") {
		c.loginMu.Lock()
		c.jwt = ""
		c.loginMu.Unlock()
		deltas, err = c.exportConsumeLogsOnce(ctx, start, end)
	}
	return deltas, err
}

func (c *Client) exportConsumeLogsOnce(ctx context.Context, start, end int64) ([]LogDelta, error) {
	ctx, cancel := context.WithTimeout(ctx, dataTimeout)
	defer cancel()
	auth, err := c.authHeader(ctx)
	if err != nil {
		return nil, err
	}
	path := fmt.Sprintf("/api/log/export?type=2&start_timestamp=%d&end_timestamp=%d", start, end)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", auth)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("new-api GET %s: %w", path, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusMethodNotAllowed {
		return nil, ErrExportUnsupported
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		var retryAfter time.Duration
		if ra := strings.TrimSpace(resp.Header.Get("Retry-After")); ra != "" {
			if secs, perr := strconv.Atoi(ra); perr == nil && secs > 0 {
				retryAfter = time.Duration(secs) * time.Second
			}
		}
		return nil, &RateLimitedError{Method: http.MethodGet, Path: path, Msg: "rate limited", RetryAfter: retryAfter}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("new-api GET %s: HTTP %d: %s", path, resp.StatusCode, MaskKeys(strings.TrimSpace(string(raw))))
	}

	// Stream NDJSON line by line (1MB max line buffer). The final line is an
	// envelope {"success":true,"data":{"count":N}} or {"success":false,"message":...}.
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	agg := map[int]*LogDelta{}
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var item struct {
			Success   *bool  `json:"success"`
			Message   string `json:"message"`
			Channel   int    `json:"channel"`
			Quota     int64  `json:"quota"`
			CreatedAt int64  `json:"created_at"`
		}
		if json.Unmarshal(line, &item) != nil {
			continue
		}
		if item.Success != nil {
			if !*item.Success {
				msg := strings.ToLower(item.Message)
				if strings.Contains(msg, "disabled") || strings.Contains(msg, "permission") || strings.Contains(msg, "not found") {
					return nil, ErrExportUnsupported
				}
				return nil, &Rejected{Method: http.MethodGet, Path: path, Message: MaskKeys(item.Message)}
			}
			continue
		}
		if item.Channel <= 0 {
			continue
		}
		d, ok := agg[item.Channel]
		if !ok {
			d = &LogDelta{ChannelID: item.Channel}
			agg[item.Channel] = d
		}
		d.QuotaSum += item.Quota
		d.Count++
		if item.CreatedAt > d.Newest {
			d.Newest = item.CreatedAt
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("new-api GET %s: stream: %w", path, err)
	}
	out := make([]LogDelta, 0, len(agg))
	for _, d := range agg {
		out = append(out, *d)
	}
	return out, nil
}

// ErrAuditUnsupported indicates the upstream deployment does not expose
// /api/audit or denies the current role access to it.
var ErrAuditUnsupported = errors.New("new-api audit unsupported")

// ChannelAuditSummary summarizes channel management audit events returned by
// GET /api/audit?category=operation&success=true in [start, end].
type ChannelAuditSummary struct {
	ChannelIDs []int // specific channel ids touched by single-channel events
	BulkChange bool  // true if a batch/tag channel mutation occurred
	Newest     int64
}

// ChannelAuditEvents reads successful operation audit entries in [start, end]
// to detect manual channel edits, enables/disables, or deletes within seconds
// (closing probe's equal-count swap and metadata-edit blind spots).
func (c *Client) ChannelAuditEvents(ctx context.Context, start, end int64) (ChannelAuditSummary, error) {
	path := fmt.Sprintf("/api/audit?category=operation&success=true&start_timestamp=%d&end_timestamp=%d&p=1&page_size=100", start, end)
	env, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		var rej *Rejected
		if (errors.As(err, &rej) && (rej.Status == http.StatusForbidden || rej.Status == http.StatusNotFound || rej.Status == http.StatusMethodNotAllowed)) ||
			strings.Contains(err.Error(), "HTTP 403") || strings.Contains(err.Error(), "HTTP 404") || strings.Contains(err.Error(), "HTTP 405") {
			return ChannelAuditSummary{}, ErrAuditUnsupported
		}
		return ChannelAuditSummary{}, err
	}
	var data struct {
		Items []struct {
			Action    string         `json:"action"`
			CreatedAt int64          `json:"created_at"`
			Other     map[string]any `json:"other"`
		} `json:"items"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return ChannelAuditSummary{}, fmt.Errorf("new-api GET /api/audit: unexpected data: %w", err)
	}
	seen := map[int]bool{}
	var out ChannelAuditSummary
	for _, it := range data.Items {
		if it.CreatedAt > out.Newest {
			out.Newest = it.CreatedAt
		}
		switch it.Action {
		case "channel.status_update", "channel.update", "channel.delete", "channel.multi_key_manage", "channel.create":
			if rawID, ok := it.Other["id"]; ok {
				if id := anyToInt(rawID); id > 0 && !seen[id] {
					seen[id] = true
					out.ChannelIDs = append(out.ChannelIDs, id)
				}
			}
		case "channel.status_update_batch", "channel.delete_batch", "channel.delete_disabled",
			"channel.tag_disable", "channel.tag_enable", "channel.tag_edit", "channel.tag_batch_set":
			out.BulkChange = true
		}
	}
	return out, nil
}

func anyToInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case int64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(x)
		return n
	default:
		return 0
	}
}
