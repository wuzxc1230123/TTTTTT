// Package newapi is the type layer of the new-api integration: the log row,
// the shared query filter, the LogSource seam the synced-log reader implements,
// and the masking of what text from new-api may quote of secrets.
//
// Migrated from new-api-sub internal/newapi, minus everything that talked to a
// pool's database (direct log mode is cut by design doc D6): what remains is
// what the MongoDB reader and the management API client share. sync.go of the
// logstore and the client itself arrive with their stages.
package newapi

import (
	"cmp"
	"context"
)

// LogSource is where a pool's logs are read from. Rows come with the pool's own
// channel ids; translating them and setting PoolID is the caller's.
type LogSource interface {
	Logs(ctx context.Context, f Filter, full bool) ([]Log, int64, error) // f.Page and f.PageSize set by the caller
	Usage(ctx context.Context, f Filter) (Usage, error)
	Stats(ctx context.Context, f Filter) ([]StatRow, error)
	UserStats(ctx context.Context, f Filter) ([]StatRow, error)
	ChannelStats(ctx context.Context, f Filter) ([]StatRow, error)
	PerfCounts(ctx context.Context, f Filter) (map[string]PerfCount, error)
	Flow(ctx context.Context, f Filter, full bool) ([]FlowRow, error)
	ExportLogs(ctx context.Context, f Filter, full bool, fn func(Log) error) error
	ChannelNames(ctx context.Context) (map[int]string, error)
}

// Prepare is the last step of every log a LogSource outside this package
// returns: mask what the text quotes of keys, and hide the end user unless the
// caller may see them.
func (l *Log) Prepare(full bool) {
	l.Content = MaskKeys(l.Content)
	l.Other = maskJSON(l.Other, MaskKeys)
	if !full {
		l.hideEndUser()
	}
}

// MaskJSON hides the keys quoted in the strings of a JSON text, as logs.other
// leaves this package.
func MaskJSON(s string) string { return maskJSON(s, MaskKeys) }

// MaxMergeRows bounds offset+size of a log page merged from several pools: each
// is read from its first row up to there.
const MaxMergeRows = 10000

// logOrder is the order of a log page across pools: newest first, then by pool,
// then as within a pool.
func logOrder(a, b Log) int {
	return cmp.Or(cmp.Compare(b.CreatedAt, a.CreatedAt), cmp.Compare(a.PoolID, b.PoolID), cmp.Compare(b.ID, a.ID))
}
