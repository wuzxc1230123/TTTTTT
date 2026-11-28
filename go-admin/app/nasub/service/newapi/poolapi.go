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
	Channel(ctx context.Context, id int) (Channel, error)
	CreateChannel(ctx context.Context, req CreateRequest) ([]int, error)
	UpdateChannel(ctx context.Context, id int, name, models string) error
	SetKey(ctx context.Context, id int, key, name, models string, extra Extra) error
	DeleteChannel(ctx context.Context, id int) error
	SetStatus(ctx context.Context, id, status int) (changed bool, err error)

	TestChannel(ctx context.Context, id int, opts TestOptions) (ok bool, msg string, secs float64, err error)

	// Logs / LogStat 按需读取一个渠道的请求日志与消耗汇总（「实时账单」
	// 页；不落库，见 service/newapi/logs.go）。
	Logs(ctx context.Context, channelID int, q LogQuery) (LogsPage, error)
	LogStat(ctx context.Context, channelID int, q LogQuery) (LogStat, error)
	// SiteStat / QuotaData 是站点级的只读统计（平台数据看板）：全站的
	// quota/rpm/tpm 与按小时×模型的用量序列，见 logs.go 与 usedata.go。
	SiteStat(ctx context.Context, q LogQuery) (LogStat, error)
	QuotaData(ctx context.Context, start, end int64) ([]QuotaDataRow, error)

	KeyStatuses(ctx context.Context, channelID int) ([]KeyStatus, error)
	SetKeyEnabled(ctx context.Context, channelID, index int, enabled bool) error

	Data(ctx context.Context, method, path string, body any) (json.RawMessage, error)
}

// compile-time proof the new-api client is the reference implementation.
var _ PoolAPI = (*Client)(nil)
