package worker

import (
	"context"
	"errors"
	"testing"

	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
)

// statAPI answers only LogStat; every other PoolAPI method would panic on the
// nil embedded interface, which is exactly the guard — mergeLogQuota may not
// call anything else.
type statAPI struct {
	newapi.PoolAPI
	calls int
	stat  newapi.LogStat
	err   error
}

func (f *statAPI) LogStat(ctx context.Context, channelID int, q newapi.LogQuery) (newapi.LogStat, error) {
	f.calls++
	return f.stat, f.err
}

func budget(n int) *rateWindow { return &rateWindow{limit: n, per: 180 * 1e9, used: map[int]int{}} }

func TestMergeLogQuotaRepairsZeroRows(t *testing.T) {
	api := &statAPI{stat: newapi.LogStat{Quota: 300}}
	pool := &connection.Pool{ID: 1, Name: "p", API: api}
	rows := map[int]*newapi.Channel{
		57: {ID: 57, UsedQuota: 0},   // the site never moved this one: repaired
		58: {ID: 58, UsedQuota: 500}, // the site keeps this one: left alone
	}
	p := &Pusher{stateRate: *budget(10)}
	p.mergeLogQuota(context.Background(), pool, rows)
	if rows[57].UsedQuota != 300 {
		t.Fatalf("channel 57: quota = %d, want the log sum 300", rows[57].UsedQuota)
	}
	if rows[58].UsedQuota != 500 {
		t.Fatalf("channel 58: quota = %d, want the site's own 500", rows[58].UsedQuota)
	}
	if api.calls != 1 {
		t.Fatalf("stat called %d times, want once (only the zero row)", api.calls)
	}
}

func TestMergeLogQuotaNilRowAndSmallStat(t *testing.T) {
	api := &statAPI{stat: newapi.LogStat{Quota: 0}} // no consumption in the logs either
	pool := &connection.Pool{ID: 1, Name: "p", API: api}
	rows := map[int]*newapi.Channel{
		57: nil,
		58: {ID: 58, UsedQuota: 0},
	}
	p := &Pusher{stateRate: *budget(10)}
	p.mergeLogQuota(context.Background(), pool, rows)
	if rows[58].UsedQuota != 0 {
		t.Fatalf("channel 58: quota = %d, want 0 kept", rows[58].UsedQuota)
	}
	if api.calls != 1 {
		t.Fatalf("stat called %d times, want once (nil row skipped)", api.calls)
	}
}

func TestMergeLogQuotaStopsAtBudgetAndError(t *testing.T) {
	// Budget of two: whatever happens, the third row is not asked this round.
	api := &statAPI{err: errors.New("HTTP 429: limited")}
	pool := &connection.Pool{ID: 1, Name: "p", API: api}
	rows := map[int]*newapi.Channel{
		57: {ID: 57, UsedQuota: 0},
		58: {ID: 58, UsedQuota: 0},
		59: {ID: 59, UsedQuota: 0},
	}
	p := &Pusher{stateRate: *budget(10)}
	p.mergeLogQuota(context.Background(), pool, rows)
	if api.calls != 1 {
		t.Fatalf("stat called %d times, want one try then stop at the error", api.calls)
	}
	// A fresh budget with a working site: exactly limit rows get asked.
	api2 := &statAPI{stat: newapi.LogStat{Quota: 1}}
	pool2 := &connection.Pool{ID: 2, Name: "q", API: api2}
	rows2 := map[int]*newapi.Channel{
		57: {ID: 57, UsedQuota: 0},
		58: {ID: 58, UsedQuota: 0},
	}
	p.mergeLogQuota(context.Background(), pool2, rows2)
	if api2.calls != 2 {
		t.Fatalf("stat called %d times, want 2 (budget covers all rows)", api2.calls)
	}
}
