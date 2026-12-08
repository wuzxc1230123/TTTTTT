package newapi

import (
	"context"
	"encoding/json"
)

// PoolAPI is everything the nasub business layer may ask of a pool's
// management API (design doc pool-dialect-design.md §4). The *Client is the
// new-api dialect's implementation; other dialects come as bridges over the
// dial package's drivers, so the business never learns which dialect a pool
// speaks.
type PoolAPI interface {
	Ping(ctx context.Context) error
	Status(ctx context.Context) (float64, error)
	Groups(ctx context.Context) ([]string, error)

	RecentChannels(ctx context.Context, page int) ([]ListedChannel, int, error)
	// RecentEnabled is the rotation set of the refresh loop: the enabled
	// channels only (the list endpoint's own status filter). See client.go.
	RecentEnabled(ctx context.Context, page int) ([]ListedChannel, int, error)
	// RecentDisabled pages the disabled channels (status=0) for adaptive
	// bulk absence detection when mass disables occur. See client.go.
	RecentDisabled(ctx context.Context, page int) ([]ListedChannel, int, error)
	// ChannelProbe / LogTailPage feed the worker's event-driven refresh: the
	// cheapest change fingerprint the list answers, and the consume-log tail
	// that names the channels that spent since a cursor. See client.go and
	// logs.go.
	ChannelProbe(ctx context.Context, status int) (total int, typeCounts map[string]int, err error)
	LogTailPage(ctx context.Context, start, end int64, page int) (LogTailPage, error)
	Channel(ctx context.Context, id int) (Channel, error)
	CreateChannel(ctx context.Context, req CreateRequest) ([]int, error)
	UpdateChannel(ctx context.Context, id int, name, models string) error
	SetKey(ctx context.Context, id int, key, name, models string, extra Extra) error
	DeleteChannel(ctx context.Context, id int) error
	SetStatus(ctx context.Context, id, status int) (changed bool, err error)

	TestChannel(ctx context.Context, id int, opts TestOptions) (ok bool, msg string, secs float64, err error)

	// LogStat 按需读取一个渠道的消耗汇总（不落库，见 service/newapi/logs.go）；
	// SiteStat / QuotaData 是站点级的只读统计（平台数据看板）：全站的
	// quota/rpm/tpm 与按小时×模型的用量序列，见 logs.go 与 usedata.go。
	LogStat(ctx context.Context, channelID int, q LogQuery) (LogStat, error)
	SiteStat(ctx context.Context, q LogQuery) (LogStat, error)
	QuotaData(ctx context.Context, start, end int64) ([]QuotaDataRow, error)

	KeyStatuses(ctx context.Context, channelID int) ([]KeyStatus, error)
	SetKeyEnabled(ctx context.Context, channelID, index int, enabled bool) error

	Data(ctx context.Context, method, path string, body any) (json.RawMessage, error)
}

// Optional high-throughput capability interfaces implemented by *Client.
// Keeping them separate from PoolAPI preserves mock compatibility and lets the
// worker auto-detect and gracefully fall back on forked/legacy deployments.

// ChannelKeyAPI reads one channel's key material off the pool's management
// API (现读现用，不落任何存储——方案 B)。The direct-official channel test
// dials the upstream with it; a multi-key channel's key field is its keys
// newline-joined. Optional: fakes without it answer 暂时无法检测.
type ChannelKeyAPI interface {
	ChannelKey(ctx context.Context, id int) (string, error)
}

// FastBulkAPI pulls large channel slices via /api/channel/search (unbounded
// page_size on standard new-api) grouped by status & type.
type FastBulkAPI interface {
	BulkChannelsByStatus(ctx context.Context, status, typeFilter, page, pageSize int) ([]ListedChannel, int, error)
}

// LogExportAPI streams consume logs in one HTTP request via /api/log/export
// (NDJSON), enabling 10-second near-realtime spend sync.
type LogExportAPI interface {
	ExportConsumeLogs(ctx context.Context, start, end int64) ([]LogDelta, error)
}

// LogStreamAPI is LogExportAPI with every log type and a row callback
// (StreamLogs): the export of the request-log sync, on its own
// rhythm (requestlogevery). Optional like the rest — a fake without it syncs no logs.
type LogStreamAPI interface {
	StreamLogs(ctx context.Context, start, end int64, fn func(LogRow) error) (ExportStat, error)
}

// BatchStatusAPI updates multiple channels' status in a single call via
// POST /api/channel/status/batch.
type BatchStatusAPI interface {
	BatchSetStatus(ctx context.Context, ids []int, status int) (int, error)
}

// AuditEventsAPI queries GET /api/audit for manual channel changes (status,
// config edits, deletes, batch ops) to detect off-band panel edits in seconds.
type AuditEventsAPI interface {
	ChannelAuditEvents(ctx context.Context, start, end int64) (ChannelAuditSummary, error)
}

// AuditPagesAPI reads the same feed page by page: the worker hands each page
// its own read token and stops when the window runs out of pages.
type AuditPagesAPI interface {
	ChannelAuditEventsPage(ctx context.Context, start, end int64, page int) (ChannelAuditSummary, bool, error)
}

// compile-time proof the new-api client implements the core and fast interfaces.
var (
	_ PoolAPI        = (*Client)(nil)
	_ FastBulkAPI    = (*Client)(nil)
	_ LogExportAPI   = (*Client)(nil)
	_ LogStreamAPI   = (*Client)(nil)
	_ BatchStatusAPI = (*Client)(nil)
	_ AuditEventsAPI = (*Client)(nil)
	_ AuditPagesAPI  = (*Client)(nil)
)
