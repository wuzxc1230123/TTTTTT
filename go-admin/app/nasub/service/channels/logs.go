package channels

import (
	"context"
	"math"
	"time"

	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/newapi"
)

// 「实时账单」：按渠道按需读取站点请求日志（实时代理查询，不落库——
// 日志同步链路已下线，架构文档「用量口径」节）。窗口钳制与上游一致：
// 单次最多查近一周（跨度与回溯同为 7 天）。

// requestLogWindow 与 requestLogReach 是查询窗口的两道上限：一次查询的
// 跨度，与能回溯多远。页面文案与它们一一对应，改动要同步 i18n；两值
// 相等（页面预设最大就是近一周），跨度钳制只在起点越过 7 天线时兜底。
const (
	requestLogWindow = 7 * 24 * time.Hour
	requestLogReach  = 7 * 24 * time.Hour
	// requestLogDefault 是未传窗口时的默认跨度（上游「最近 1 小时」）。
	requestLogDefault = time.Hour
)

// RequestLogQuery is one bill-page search: the window in Unix seconds
// (End 0 = now), an optional model filter and the placement's pool (0 = the
// lead one), plus the page.
type RequestLogQuery struct {
	PoolID    int64
	Start     int64
	End       int64
	ModelName string
	PageIndex int
	PageSize  int
}

// RequestLogRow is one request as the bill page shows it: the new-api log
// row with the site's quota turned into the estimated dollars, the stream
// speed computed, and the cache counts pulled out of the log's other JSON.
// TokenName is the site-side name of the token that made the request — an
// identifier of the site's own customers: it stays blank for a supplier
// (the bill is shared, the site's customer list is not).
type RequestLogRow struct {
	Id                  int64   `json:"id"`
	CreatedAt           int64   `json:"created_at"`
	ModelName           string  `json:"model_name"`
	IsStream            bool    `json:"is_stream"`
	StreamSpeed         float64 `json:"stream_speed,omitempty"` // tokens/s, streams only
	PromptTokens        int     `json:"prompt_tokens"`
	CompletionTokens    int     `json:"completion_tokens"`
	CacheTokens         int     `json:"cache_tokens,omitempty"`
	CacheCreationTokens int     `json:"cache_creation_tokens,omitempty"`
	FRTMs               int     `json:"frt_ms,omitempty"`
	UseTime             int     `json:"use_time"` // 站点记整数秒：不足 1 秒记 0，页面按「<1秒」呈现
	Usd                 float64 `json:"usd"`
	Type                int     `json:"type"`
	Content             string  `json:"content"` // 失败原因（type 5）或系统内容；成功为空
	TokenName           string  `json:"token_name"`
}

// RequestLogsResult is the bill page's answer: one page of rows plus the
// whole-filter totals (the request count is the site's count of the filter,
// the sum is consume-only) and which pool answered.
type RequestLogsResult struct {
	List      []RequestLogRow `json:"list"`
	Count     int64           `json:"count"`
	SumUsd    float64         `json:"sum_usd"`
	PoolID    int64           `json:"pool_id"`
	PoolName  string          `json:"pool_name"`
	QueriedAt int64           `json:"queried_at"` // Unix seconds of the query
}

// RequestLogs reads one channel's request logs live from its pool. The
// caller's scope decides which channels it may ask about (operable), and the
// window is clamped to what the page promises (≤7-day span, ≤7 days back).
func (s Service) RequestLogs(ctx context.Context, c Caller, channelID int, q RequestLogQuery) (RequestLogsResult, error) {
	t, err := s.operable(ctx, runtime.Orm(), c, channelID)
	if err != nil {
		return RequestLogsResult{}, err
	}
	l, err := lead(t, q.PoolID)
	if err != nil {
		return RequestLogsResult{}, err
	}
	start, end := clampLogWindow(q.Start, q.End, time.Now())
	lq := newapi.LogQuery{
		Start:     start,
		End:       end,
		ModelName: q.ModelName,
		Page:      q.PageIndex,
		PageSize:  q.PageSize,
	}
	page, err := l.pool.API.Logs(ctx, l.p.NewAPIID, lq)
	if err != nil {
		return RequestLogsResult{}, UpstreamErr(err)
	}
	out := RequestLogsResult{
		List:      make([]RequestLogRow, 0, len(page.Items)),
		Count:     page.Total,
		PoolID:    l.pool.ID,
		PoolName:  l.pool.Name,
		QueriedAt: time.Now().Unix(),
	}
	// 汇总与列表同源同窗（消耗口径 type=2，失败请求不计金额）。stat 失败
	// 不连坐明细页：合计留 0（页面口径注明估算），错误原样浮出。
	stat, statErr := l.pool.API.LogStat(ctx, l.p.NewAPIID, lq)
	if statErr != nil {
		return out, UpstreamErr(statErr)
	}
	out.SumUsd = quotaUsd(stat.Quota, l.pool.QuotaPerUnit)
	for _, it := range page.Items {
		out.List = append(out.List, requestLogRow(it, l.pool.QuotaPerUnit, c.Supplier))
	}
	return out, nil
}

// clampLogWindow applies the page's promise to whatever the client sent: a
// missing end is now, a missing start is an hour back, a span over 7 days is
// cut to 7 days, and a reach past 7 days is pulled up to 7 days ago.
func clampLogWindow(start, end int64, now time.Time) (int64, int64) {
	if end <= 0 || end > now.Unix() {
		end = now.Unix()
	}
	floor := now.Add(-requestLogReach).Unix()
	if start <= 0 {
		start = end - int64(requestLogDefault.Seconds())
	}
	if span := end - start; span > int64(requestLogWindow.Seconds()) {
		start = end - int64(requestLogWindow.Seconds())
	}
	if start < floor {
		start = floor
	}
	if start > end {
		start = end
	}
	return start, end
}

// quotaUsd turns a quota figure into the pool's dollars; 0 when the pool's
// unit is unknown (the figure is unreadable anyway).
func quotaUsd(quota int64, perUnit float64) float64 {
	if perUnit <= 0 {
		return 0
	}
	return float64(quota) / perUnit
}

// requestLogRow converts one new-api log entry for the page: dollars by the
// pool's unit, stream speed when it streamed, cache counts and frt only when
// the site wrote them. forSupplier blanks TokenName: the site's token names
// are its own customers' identifiers and do not reach a supplier. A negative
// frt is the site's "never set" sentinel (FirstResponseTime defaults to
// start−1s on non-stream relays), not a time.
func requestLogRow(it newapi.LogEntry, perUnit float64, forSupplier bool) RequestLogRow {
	frt := int(it.Extra.FRTMs)
	if frt < 0 {
		frt = 0
	}
	tokenName := it.TokenName
	if forSupplier {
		tokenName = ""
	}
	row := RequestLogRow{
		Id:                  it.Id,
		CreatedAt:           it.CreatedAt,
		ModelName:           it.ModelName,
		IsStream:            it.IsStream,
		PromptTokens:        it.PromptTokens,
		CompletionTokens:    it.CompletionTokens,
		UseTime:             it.UseTime,
		Usd:                 quotaUsd(it.Quota, perUnit),
		Type:                it.Type,
		Content:             it.Content,
		TokenName:           tokenName,
		CacheTokens:         int(it.Extra.CacheTokens),
		CacheCreationTokens: int(it.Extra.CacheCreationTokens),
		FRTMs:               frt,
	}
	if it.IsStream && it.UseTime > 0 {
		row.StreamSpeed = math.Round(float64(it.CompletionTokens)/float64(it.UseTime)*10) / 10
	}
	return row
}
