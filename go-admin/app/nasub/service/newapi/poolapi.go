package newapi

import (
	"context"
	"encoding/json"
	"time"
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
	UpdateChannel(ctx context.Context, id int, name, models, testModel string) error
	SetKey(ctx context.Context, id int, key, name, models, testModel, baseURL string) error
	DeleteChannel(ctx context.Context, id int) error
	SetStatus(ctx context.Context, id, status int) (changed bool, err error)

	TestChannel(ctx context.Context, id int, opts TestOptions) (ok bool, msg string, secs float64, err error)

	ExportLogs(ctx context.Context, start, end int64, fn func(Log) error) (count int, served time.Time, err error)

	KeyStatuses(ctx context.Context, channelID int) ([]KeyStatus, error)
	SetKeyEnabled(ctx context.Context, channelID, index int, enabled bool) error

	Data(ctx context.Context, method, path string, body any) (json.RawMessage, error)
}

// LogSupporter is the optional capability of a pool whose dialect can export
// usage logs (new-api can; a read-mostly dialect cannot). Callers that would
// otherwise retry forever check it first.
type LogSupporter interface{ SupportsLogExport() bool }

// compile-time proof the new-api client is the reference implementation.
var _ PoolAPI = (*Client)(nil)
var _ LogSupporter = (*Client)(nil)

// SupportsLogExport is always true for new-api: the export route is what the
// whole sync design (D6) stands on.
func (c *Client) SupportsLogExport() bool { return true }
