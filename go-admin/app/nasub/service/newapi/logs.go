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
	"slices"
	"strconv"
	"strings"
	"time"
)

// 站点日志的读取：/api/log/stat 与 /api/log/ 尾页按需查（设计文档 D6：站点无
// 数据库连接）。/api/log/export 是 worker 的一条流：实时消耗与请求日志落库
// （只落有归属的消费日志，见 requestlog 包）读同一份导出。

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

// LogRow is one line of /api/log/export: new-api's log as its JSON declares
// it. ChannelID is the site's own channel id (the JSON key is "channel").
type LogRow struct {
	ID                int64           `json:"id"`
	UserID            int             `json:"user_id"`
	CreatedAt         int64           `json:"created_at"`
	Type              int             `json:"type"`
	Content           string          `json:"content"`
	Username          string          `json:"username"`
	TokenName         string          `json:"token_name"`
	ModelName         string          `json:"model_name"`
	Quota             int64           `json:"quota"`
	PromptTokens      int64           `json:"prompt_tokens"`
	CompletionTokens  int64           `json:"completion_tokens"`
	UseTime           int64           `json:"use_time"`
	IsStream          bool            `json:"is_stream"`
	ChannelID         int             `json:"channel"`
	ChannelName       string          `json:"channel_name"`
	TokenID           int             `json:"token_id"`
	Group             string          `json:"group"`
	IP                string          `json:"ip"`
	RequestID         string          `json:"request_id"`
	UpstreamRequestID string          `json:"upstream_request_id"`
	Other             json.RawMessage `json:"other"`
}

// new-api's log types, in its own numbering (it documents: do not renumber).
const (
	LogTypeTopup   = 1
	LogTypeConsume = 2
	LogTypeManage  = 3
	LogTypeSystem  = 4
	LogTypeError   = 5
	LogTypeRefund  = 6
	LogTypeLogin   = 7
)

// ExportStat is what a finished export says about itself. Lines is how many
// log lines were read and Skipped how many were too long to take (dropped, a
// row each); Reported is the count the final envelope claims, -1 when the
// envelope carried none (a fork that does not say). Served is the site's own
// clock at the start of the response (its Date header), 0 absent.
type ExportStat struct {
	Lines    int
	Skipped  int
	Reported int
	Served   int64
}

// Complete reports whether the stream was read whole. An export that reports
// no count cannot contradict the lines read, so it counts as complete. A line
// skipped for its length was seen: the site counted it, and the sync decided
// not to take it — that is a whole read missing one row by choice, not a
// window the site still owes.
func (s ExportStat) Complete() bool { return s.Reported < 0 || s.Reported == s.Lines+s.Skipped }

// maxLine is the longest log line the export reader takes. new-api keeps the
// prompt itself out of its logs; a line beyond this is one row's oversized
// metadata.
const maxLine = 1024 * 1024

// nextLine reads one line off the stream without its newline. A line longer
// than maxLine is read to its end and answered as tooLong: the row it carries
// is dropped and the stream goes on. It used to end the export — the scanner
// refused the token — and a site with one such row broke every read of the
// window holding it, at any window size: the request-log sync stood still on
// that window for good.
func nextLine(br *bufio.Reader) (line []byte, tooLong bool, err error) {
	chunk, rerr := br.ReadSlice('\n')
	if rerr == nil {
		return trimEOL(chunk), false, nil // the whole line, still in the reader's buffer
	}
	if errors.Is(rerr, io.EOF) {
		if len(chunk) == 0 {
			return nil, false, io.EOF
		}
		return trimEOL(chunk), false, nil // the last line, written without a newline
	}
	if !errors.Is(rerr, bufio.ErrBufferFull) {
		return nil, false, rerr // the stream itself failed
	}
	// The line outgrew the reader's buffer: copy what is there and read on.
	// Up to maxLine+2 bytes are held (the line's ending is two at most); at
	// the line's end the content itself is measured.
	buf := append([]byte(nil), chunk...)
	for {
		chunk, rerr = br.ReadSlice('\n')
		if tooLong || len(buf) > maxLine+2 {
			tooLong = true
			buf = buf[:0] // nothing more of this line is kept; it is read out all the same
		} else {
			buf = append(buf, chunk...)
		}
		switch {
		case errors.Is(rerr, bufio.ErrBufferFull):
			continue
		case rerr == nil, errors.Is(rerr, io.EOF):
			line = trimEOL(buf)
			if len(line) > maxLine {
				return nil, true, nil
			}
			return line, tooLong, nil // EOF: the stream ends on this line
		default:
			return nil, false, rerr
		}
	}
}

// trimEOL strips a line's ending.
func trimEOL(line []byte) []byte {
	return bytes.TrimRight(line, "\r\n")
}

// DeltaAgg folds consume rows into per-channel deltas: the aggregation of
// ExportConsumeLogs, on its own so the worker can fold the same stream it
// hands to the request-log sync.
type DeltaAgg struct {
	agg map[int]*LogDelta
}

// Add folds one row; rows without a channel are not a channel's spend. It
// does not look at the type: the consume export is filtered by the site, and
// a caller reading every type filters the consume rows itself.
func (d *DeltaAgg) Add(r LogRow) {
	if r.ChannelID <= 0 {
		return
	}
	x, ok := d.agg[r.ChannelID]
	if !ok {
		if d.agg == nil {
			d.agg = map[int]*LogDelta{}
		}
		x = &LogDelta{ChannelID: r.ChannelID}
		d.agg[r.ChannelID] = x
	}
	x.QuotaSum += r.Quota
	x.Count++
	if r.CreatedAt > x.Newest {
		x.Newest = r.CreatedAt
	}
}

// Take is Add in the shape the export's row callback takes.
func (d *DeltaAgg) Take(r LogRow) error {
	d.Add(r)
	return nil
}

// Deltas answers the folded channels in id order.
func (d *DeltaAgg) Deltas() []LogDelta {
	out := make([]LogDelta, 0, len(d.agg))
	for _, x := range d.agg {
		out = append(out, *x)
	}
	slices.SortFunc(out, func(a, b LogDelta) int { return a.ChannelID - b.ChannelID })
	return out
}

// ExportConsumeLogs streams consume logs (type=2) in [start, end] via
// GET /api/log/export (one NDJSON line per log, single GA rate-limit call, no
// 100-row pagination or 3000-row cap) and aggregates them per channel_id.
func (c *Client) ExportConsumeLogs(ctx context.Context, start, end int64) ([]LogDelta, error) {
	var agg DeltaAgg
	if _, err := c.exportLogs(ctx, start, end, LogTypeConsume, agg.Take); err != nil {
		return nil, err
	}
	return agg.Deltas(), nil
}

// StreamLogs is ExportConsumeLogs with every log type and one row at a time:
// the worker's request-log sync reads its own export, on its ten-minute
// rhythm apart from the realtime spend's (the site lets a user run one export
// at a time, so the worker never runs both on one pool at once). fn's error
// ends the stream and is the answer.
func (c *Client) StreamLogs(ctx context.Context, start, end int64, fn func(LogRow) error) (ExportStat, error) {
	return c.exportLogs(ctx, start, end, 0, fn)
}

// exportLogs runs streamOnce; in login mode it runs it once more after a
// forced re-login when the access JWT was revoked mid-flight (as call does).
// The retry is only taken when no row was delivered: the site answers 401
// before the first line, and a fn that already took rows cannot take them twice.
func (c *Client) exportLogs(ctx context.Context, start, end int64, typ int, fn func(LogRow) error) (ExportStat, error) {
	stat, err := c.streamOnce(ctx, start, end, typ, fn)
	if err != nil && stat.Lines == 0 && c.loginMode && strings.Contains(err.Error(), "HTTP 401") {
		c.loginMu.Lock()
		c.jwt = ""
		c.loginMu.Unlock()
		stat, err = c.streamOnce(ctx, start, end, typ, fn)
	}
	return stat, err
}

// streamOnce performs one export and hands every log line to fn; typ 0 takes
// every type. A transport failure, a refusal, or a stream that broke off is
// an error, with whatever the export had said about itself until then.
func (c *Client) streamOnce(ctx context.Context, start, end int64, typ int, fn func(LogRow) error) (ExportStat, error) {
	ctx, cancel := context.WithTimeout(ctx, dataTimeout)
	defer cancel()
	stat := ExportStat{Reported: -1}
	auth, err := c.authHeader(ctx)
	if err != nil {
		return stat, err
	}
	path := fmt.Sprintf("/api/log/export?start_timestamp=%d&end_timestamp=%d", start, end)
	if typ != 0 {
		path += fmt.Sprintf("&type=%d", typ)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return stat, err
	}
	req.Header.Set("Authorization", auth)
	resp, err := c.http.Do(req)
	if err != nil {
		return stat, fmt.Errorf("new-api GET %s: %w", path, err)
	}
	defer resp.Body.Close()
	if served, perr := http.ParseTime(resp.Header.Get("Date")); perr == nil {
		stat.Served = served.Unix()
	}

	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusMethodNotAllowed {
		return stat, ErrExportUnsupported
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		var retryAfter time.Duration
		if ra := strings.TrimSpace(resp.Header.Get("Retry-After")); ra != "" {
			if secs, perr := strconv.Atoi(ra); perr == nil && secs > 0 {
				retryAfter = time.Duration(secs) * time.Second
			}
		}
		return stat, &RateLimitedError{Method: http.MethodGet, Path: path, Msg: "rate limited", RetryAfter: retryAfter}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return stat, fmt.Errorf("new-api GET %s: HTTP %d: %s", path, resp.StatusCode, MaskKeys(strings.TrimSpace(string(raw))))
	}

	// Stream NDJSON line by line. The final line is an envelope
	// {"success":true,"data":{"count":N}} or {"success":false,"message":...}.
	br := bufio.NewReaderSize(resp.Body, 64*1024)
	for {
		line, tooLong, rerr := nextLine(br)
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return stat, fmt.Errorf("new-api GET %s: stream: %w", path, rerr)
		}
		if tooLong {
			stat.Skipped++ // one row dropped for its size; the count says so
			continue
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var item struct {
			Success *bool  `json:"success"`
			Message string `json:"message"`
			Data    *struct {
				Count int `json:"count"`
			} `json:"data"`
			LogRow
		}
		if json.Unmarshal(line, &item) != nil {
			continue
		}
		if item.Success != nil {
			if !*item.Success {
				msg := strings.ToLower(item.Message)
				if strings.Contains(msg, "disabled") || strings.Contains(msg, "permission") || strings.Contains(msg, "not found") {
					return stat, ErrExportUnsupported
				}
				return stat, &Rejected{Method: http.MethodGet, Path: path, Message: MaskKeys(item.Message)}
			}
			if item.Data != nil {
				stat.Reported = item.Data.Count
			}
			continue
		}
		stat.Lines++
		if err := fn(item.LogRow); err != nil {
			return stat, err
		}
	}
	return stat, nil
}

// ErrAuditUnsupported indicates the upstream deployment does not expose
// /api/audit or denies the current role access to it.
var ErrAuditUnsupported = errors.New("new-api audit unsupported")

// ChannelAuditEvent is one single-channel audit entry with its actor. The
// actor fields attribute a remote change to its origin: rows whose Username
// matches the pool's service identity are echoes of our own pushes, anything
// else changed the channel out of band.
type ChannelAuditEvent struct {
	ChannelID int
	Action    string
	Username  string // site actor (empty on legacy shapes that carry none)
	TokenRef  string // token fingerprint of the credential that made the call
	At        int64  // event time, unix seconds
}

// ChannelAuditSummary summarizes channel management audit events returned by
// GET /api/audit?category=operation&success=true in [start, end].
type ChannelAuditSummary struct {
	Events []ChannelAuditEvent // one per distinct touched channel (first action wins)
	// ChannelIDs is derived from Events — the touched ids in order — kept so
	// existing consumers keep working; new attribution code reads Events.
	ChannelIDs []int
	BulkChange bool
	Newest     int64
}

// auditOther is an audit entry's "other" field. new-api serves it as an
// object. Before it had an audit table (2026-09) the operation entries were
// rows of the logs table with "other" in a text column, and a build that
// serves those raw sends the JSON as a string — so both are taken, and
// anything else (missing, null, not an object) reads as empty instead of
// failing the whole page.
type auditOther map[string]any

func (o *auditOther) UnmarshalJSON(data []byte) error {
	*o = nil
	var m map[string]any
	if json.Unmarshal(data, &m) == nil {
		*o = m
		return nil
	}
	var text string
	if json.Unmarshal(data, &text) == nil && json.Unmarshal([]byte(text), &m) == nil {
		*o = m
	}
	return nil
}

// opParam answers one operation parameter of an entry's metadata, wherever
// the deployment's build put it. new-api nests the operation under "op" —
// {"op": {"action": ..., "params": {"id": ...}}} — since operation audits
// exist (2026-06 in the logs table, 2026-09 behind /api/audit). A build that
// flattens the parameters into "other" itself is read as well, nested first.
func opParam(other auditOther, key string) (any, bool) {
	if op, ok := other["op"].(map[string]any); ok {
		if params, ok := op["params"].(map[string]any); ok {
			if v, ok := params[key]; ok {
				return v, true
			}
		}
	}
	v, ok := other[key]
	return v, ok
}

// opAction is the entry's action as the operation itself names it: the row's
// own action column is empty on the logs-table rows, which had none.
func opAction(other auditOther) string {
	if op, ok := other["op"].(map[string]any); ok {
		if action, ok := op["action"].(string); ok {
			return action
		}
	}
	return ""
}

// auditPageSize is how many audit entries one page of the feed carries.
const auditPageSize = 100

// ChannelAuditEvents reads the first page of successful operation audit
// entries in [start, end] to detect manual channel edits, enables/disables, or
// deletes within seconds (closing probe's equal-count swap and metadata-edit
// blind spots). A window that may hold more than a page is read with
// ChannelAuditEventsPage.
//
// A site without /api/audit — every new-api before 2026-09 — answers
// ErrAuditUnsupported, and the regular refresh is what notices those edits.
func (c *Client) ChannelAuditEvents(ctx context.Context, start, end int64) (ChannelAuditSummary, error) {
	sum, _, err := c.ChannelAuditEventsPage(ctx, start, end, 1)
	return sum, err
}

// ChannelAuditEventsPage reads page (from 1) of the successful operation audit
// entries in [start, end] and answers whether the window has more pages. A
// ten-second window holds more than one page whenever many channels change
// at once — this system's own bulk push above all, whose entries come back
// here as echoes — so a reader that stops at the first page misses a hand
// edit that lands behind them, and the window is never read again.
func (c *Client) ChannelAuditEventsPage(ctx context.Context, start, end int64, page int) (ChannelAuditSummary, bool, error) {
	if page < 1 {
		page = 1
	}
	path := fmt.Sprintf("/api/audit?category=operation&success=true&start_timestamp=%d&end_timestamp=%d&p=%d&page_size=%d", start, end, page, auditPageSize)
	env, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		var rej *Rejected
		if (errors.As(err, &rej) && (rej.Status == http.StatusForbidden || rej.Status == http.StatusNotFound || rej.Status == http.StatusMethodNotAllowed)) ||
			strings.Contains(err.Error(), "HTTP 403") || strings.Contains(err.Error(), "HTTP 404") || strings.Contains(err.Error(), "HTTP 405") {
			return ChannelAuditSummary{}, false, ErrAuditUnsupported
		}
		return ChannelAuditSummary{}, false, err
	}
	var data struct {
		Items []struct {
			Action    string     `json:"action"`
			CreatedAt int64      `json:"created_at"`
			Username  string     `json:"username"`
			TokenRef  string     `json:"token_ref"`
			Other     auditOther `json:"other"`
		} `json:"items"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return ChannelAuditSummary{}, false, fmt.Errorf("new-api GET /api/audit: unexpected data: %w", err)
	}
	seen := map[int]bool{}
	var out ChannelAuditSummary
	for _, it := range data.Items {
		if it.CreatedAt > out.Newest {
			out.Newest = it.CreatedAt
		}
		action := it.Action
		if action == "" {
			action = opAction(it.Other)
		}
		switch action {
		case "channel.status_update", "channel.update", "channel.delete", "channel.multi_key_manage", "channel.upstream_apply":
			// One channel changed by hand on the site: its id, to read it now,
			// together with who made the change (attribution). (channel.create
			// names no channel — only a count — and the channel it makes is not
			// one of ours; channel.key_view changes nothing.)
			if rawID, ok := opParam(it.Other, "id"); ok {
				if id := anyToInt(rawID); id > 0 && !seen[id] {
					seen[id] = true
					out.Events = append(out.Events, ChannelAuditEvent{ChannelID: id, Action: action,
						Username: it.Username, TokenRef: it.TokenRef, At: it.CreatedAt})
					out.ChannelIDs = append(out.ChannelIDs, id)
				}
			}
		case "channel.status_update_batch", "channel.delete_batch", "channel.delete_disabled",
			"channel.tag_disable", "channel.tag_enable", "channel.tag_edit", "channel.tag_batch_set",
			"channel.upstream_apply_all":
			out.BulkChange = true
		}
	}
	// The site counts the window's entries; a build that does not is read
	// until a page comes back short.
	more := len(data.Items) == auditPageSize
	if data.Total > 0 {
		more = page*auditPageSize < data.Total
	}
	return out, more, nil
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
