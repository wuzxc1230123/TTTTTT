package worker

import (
	"context"
	"errors"
	"testing"
	"time"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
)

// The disable-detection and bill-watch chain, end to end: a channel absent
// from the enabled pages goes to the backlog, the point read tells disable
// from delete, a FAILED read stays in the backlog (the suppression never
// rests on a failed read), long-confirmed disables are skipped, and the
// watched bill closes only after the settle floor — or when the window runs
// out. The rotation yields the checks its leftover budget.

func TestAbsentDisabledRegistersBillWatch(t *testing.T) {
	api := &refreshAPI{enabled: 9, disabled: 1, tail: []int{}, rows: map[int]*newapi.Channel{}}
	p, pool := refreshPusher(t, api, 81)
	seedPlacement(t, p.DB, 500, 81, "created", idPtr(11)) // stays enabled
	seedPlacement(t, p.DB, 501, 81, "created", idPtr(12)) // flips to disabled off-band
	api.list = []newapi.ListedChannel{{Channel: newapi.Channel{ID: 11, Status: 1}}}
	api.listTotal = 1
	// First pass seeds an "enabled" cache for channel 12, so its later
	// absence is meaningful.
	api.list = []newapi.ListedChannel{
		{Channel: newapi.Channel{ID: 11, Status: 1}},
		{Channel: newapi.Channel{ID: 12, Status: 1}},
	}
	api.listTotal = 2
	round(t, p, pool)
	if ids := p.cur(81).backlog; len(ids) != 0 {
		t.Fatalf("round 1 left a backlog: %v", ids)
	}

	// Channel 12 is disabled on the site: it is gone from the enabled
	// pages, and the point read says status 2.
	api.list = []newapi.ListedChannel{{Channel: newapi.Channel{ID: 11, Status: 1}}}
	api.listTotal = 1
	api.rows[12] = &newapi.Channel{ID: 12, Status: 2, UsedQuota: 700}
	round(t, p, pool) // completes the pass, queues the mop-up
	round(t, p, pool) // drains the backlog: the point read

	var ch models.Channel
	ch = models.Channel{}
	if err := p.DB.First(&ch, "id = ?", 501).Error; err != nil {
		t.Fatal(err)
	}
	if ch.CachedStatus == nil || *ch.CachedStatus != 2 {
		t.Fatalf("channel 501: cached_status = %v, want the point read's 2", ch.CachedStatus)
	}
	var row models.BillCheck
	if err := p.DB.Where("channel_id = ?", 501).First(&row).Error; err != nil {
		t.Fatalf("no bill watch for the freshly disabled channel: %v", err)
	}
	if row.Done || row.NewApiId != 12 || row.PoolId != 81 {
		t.Fatalf("watch row = %+v, want an open watch of pool 81 / api 12", row)
	}
	if ids := p.cur(81).backlog; len(ids) != 0 {
		t.Fatalf("a confirmed disable must leave the backlog, got %v", ids)
	}
}

func TestFailedPointReadStaysInBacklog(t *testing.T) {
	api := &refreshAPI{enabled: 9, disabled: 1, tail: []int{}, rows: map[int]*newapi.Channel{}}
	p, pool := refreshPusher(t, api, 82)
	seedPlacement(t, p.DB, 500, 82, "created", idPtr(11))
	seedPlacement(t, p.DB, 501, 82, "created", idPtr(12))
	// Round one confirms both enabled; the pool's disabled count then grows
	// (12 flipped off-band) — the fingerprint drift the pass needs.
	api.list = []newapi.ListedChannel{
		{Channel: newapi.Channel{ID: 11, Status: 1}},
		{Channel: newapi.Channel{ID: 12, Status: 1}},
	}
	api.listTotal = 2
	round(t, p, pool)

	// Channel 12 is absent from the enabled pages and the by-id read FAILS:
	// it must stay in the backlog, and no suppression may form around it.
	api.list = []newapi.ListedChannel{{Channel: newapi.Channel{ID: 11, Status: 1}}}
	api.listTotal = 1
	api.disabled = 2
	round(t, p, pool) // the drift pass: 12 absent from the pages → backlog
	api.rows[12] = &newapi.Channel{ID: 12, Status: 2, UsedQuota: 300} // a spend: keeps mergeLogQuota out
	api.readErr = errors.New("HTTP 429: limited")
	round(t, p, pool) // the failed point read: nothing lands, 12 stays queued
	if ids := p.cur(82).backlog; len(ids) != 1 || ids[0] != 12 {
		t.Fatalf("backlog after a failed point read = %v, want [12] still queued", ids)
	}
	// Now the read goes through: the disable is confirmed, the watch opens.
	api.readErr = nil
	round(t, p, pool)
	var row models.BillCheck
	if err := p.DB.Where("channel_id = ?", 501).First(&row).Error; err != nil {
		t.Fatalf("the retried read must confirm the disable and open the watch: %v", err)
	}
	if ids := p.cur(82).backlog; len(ids) != 0 {
		t.Fatalf("backlog = %v, want the confirmed id gone", ids)
	}
}

func TestLongConfirmedDisableIsSuppressed(t *testing.T) {
	api := &refreshAPI{enabled: 9, disabled: 1, tail: []int{}, rows: map[int]*newapi.Channel{}}
	p, pool := refreshPusher(t, api, 83)
	seedPlacement(t, p.DB, 500, 83, "created", idPtr(11))
	// Channel 12: disabled, and its snapshot confirmed that over an hour ago.
	seedPlacement(t, p.DB, 501, 83, "created", idPtr(12))
	old := float64(0)
	if err := p.DB.Model(&models.Channel{}).Where("id = ?", 501).
		Updates(map[string]any{"cached_status": 3, "cached_updated_at": time.Now().Add(-time.Hour).Unix()}).Error; err != nil {
		t.Fatal(err)
	}
	_ = old
	api.list = []newapi.ListedChannel{{Channel: newapi.Channel{ID: 11, Status: 1}}}
	api.listTotal = 1

	round(t, p, pool) // the pass: 12 absent, but its stale confirmation suppresses the read
	if ids := p.cur(83).backlog; len(ids) != 0 {
		t.Fatalf("a long-confirmed disable was queued again: %v", ids)
	}
	if api.idCalls != 0 {
		t.Fatalf("by-id reads = %d, want 0 (suppressed)", api.idCalls)
	}
}

func TestBillWatchSettleFloor(t *testing.T) {
	db := refreshDB(t)
	channels.RegisterBillCheck(context.Background(), db, 7, 21, 500, "disabled", "ch")
	var row models.BillCheck
	if err := db.Where("channel_id = ?", 500).First(&row).Error; err != nil {
		t.Fatal(err)
	}
	firstSeen := row.FirstSeen
	tooEarly := firstSeen + 60 // 1 minute past the disable: stability means nothing yet

	// Two equal reads before the floor must NOT close the row.
	if closed := channels.ReadBillCheck(context.Background(), db, 500, 400, tooEarly); closed {
		t.Fatalf("an early stable read closed the watch")
	}
	if closed := channels.ReadBillCheck(context.Background(), db, 500, 400, tooEarly + int64(channels.BillCheckEvery.Seconds())); closed {
		t.Fatalf("the second early stable read closed the watch before the settle floor")
	}
	// A late equal read — the floor has passed — closes it.
	if closed := channels.ReadBillCheck(context.Background(), db, 500, 400, firstSeen+int64(channels.BillSettleFloor.Seconds())+10); !closed {
		t.Fatalf("the stable read past the settle floor did not close the watch")
	}
}

func TestBillWatchWindowForcesClose(t *testing.T) {
	db := refreshDB(t)
	channels.RegisterBillCheck(context.Background(), db, 7, 21, 501, "disabled", "ch")
	var row models.BillCheck
	if err := db.Where("channel_id = ?", 501).First(&row).Error; err != nil {
		t.Fatal(err)
	}
	// A still-moving bill at the window's end: forced close, the residual
	// waits for the daily pass.
	if closed := channels.ReadBillCheck(context.Background(), db, 501, 900, row.Until+5); !closed {
		t.Fatalf("the window ran out without closing the watch")
	}
}

func TestChecksYieldToRotationBudget(t *testing.T) {
	// A round whose rotation spent everything: the checks must not read at
	// all (yield), and a watch row keeps its due stamp.
	api := &refreshAPI{enabled: 9, disabled: 1, tail: []int{}, rows: map[int]*newapi.Channel{}}
	p, pool := refreshPusher(t, api, 84)
	// A tiny budget the rotation drains entirely: 5 calls, 5 pages read.
	p.stateRate = *budget(1) // one page call drains it (no placements: no by-id reads)
	channels.RegisterBillCheck(context.Background(), p.DB, 84, 21, 500, "disabled", "ch")
	// Make the row due now.
	p.DB.Model(&models.BillCheck{}).Where("channel_id = ?", 500).Update("due_at", time.Now().Unix()-1)
	statAPI := &statCountAPI{refreshAPI: api, stat: newapi.LogStat{Quota: 111}}
	pool.API = statAPI

	api.list = make([]newapi.ListedChannel, 0, 5)
	for i := 0; i < 5; i++ {
		api.list = append(api.list, newapi.ListedChannel{Channel: newapi.Channel{ID: 200 + i, Status: 1}})
	}
	api.listTotal = 5
	round(t, p, pool)
	// statCalls counts mergeLogQuota's legitimate stats too; the yield is
	// proven by the watch row: never read, never closed.
	var row models.BillCheck
	if err := p.DB.Where("channel_id = ?", 500).First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Done || row.LastQuota != 0 || row.StableRead != 0 {
		t.Fatalf("the watch was read on a drained budget: %+v", row)
	}
}

// statCountAPI counts the log-stat reads on top of the refresh fake.
type statCountAPI struct {
	*refreshAPI
	stat       newapi.LogStat
	statCalls int
}

func (f *statCountAPI) LogStat(ctx context.Context, channelID int, q newapi.LogQuery) (newapi.LogStat, error) {
	f.statCalls++
	return f.stat, nil
}

func TestBillCheckWritesUnitConvertedAndYieldsUnknownUnit(t *testing.T) {
	// A landed figure is converted from the pool's unit to the home unit and
	// takes the larger of itself and the stored value; with the pool's unit
	// unknown nothing lands.
	db := refreshDB(t)
	pools := connection.Fixed(
		&connection.Pool{ID: 1, Name: "home", QuotaPerUnit: 500000},
		&connection.Pool{ID: 2, Name: "site", QuotaPerUnit: 250000}, // half the home unit
		&connection.Pool{ID: 3, Name: "unknown", QuotaPerUnit: 0},
	)
	if err := db.Create(&models.Channel{Id: 500, WantStatus: 2}).Error; err != nil {
		t.Fatal(err)
	}
	db.Model(&models.Channel{}).Where("id = ?", 500).Updates(map[string]any{"cached_used_quota": 10.0})

	// Pool 2, quota 500_000 of its own unit = 1_000_000 of the home unit = $2.
	channels.WriteWatchedBill(context.Background(), db, pools, 2, 500, 500_000, nil)
	var ch models.Channel
	db.First(&ch, "id = ?", 500)
	if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 1_000_000 {
		t.Fatalf("converted quota = %v, want 1000000", ch.CachedUsedQuota)
	}
	// A smaller read changes nothing.
	channels.WriteWatchedBill(context.Background(), db, pools, 2, 500, 100_000, nil)
	db.First(&ch, "id = ?", 500)
	if *ch.CachedUsedQuota != 1_000_000 {
		t.Fatalf("a smaller read moved the stored figure: %v", *ch.CachedUsedQuota)
	}
	// Unknown unit: nothing lands, the caller keeps the row open.
	if channels.WriteWatchedBill(context.Background(), db, pools, 3, 500, 999_999, nil) {
		t.Fatalf("a unit-unknown pool landed a figure")
	}
}

func TestTailWindowResumesWithoutSkipping(t *testing.T) {
	// A window the page cap cuts short keeps both cursors: the next round
	// resumes the SAME window (re-reading its pages), and only a fully read
	// window moves the low cursor. The old single cursor jumped ahead and
	// skipped the window's older half.
	api := &refreshAPI{enabled: 9, disabled: 1, rows: map[int]*newapi.Channel{}}
	p, pool := refreshPusher(t, api, 85)
	seedPlacement(t, p.DB, 500, 85, "created", idPtr(11))
	api.rows[11] = &newapi.Channel{ID: 11, Status: 1}

	p.ensureMaps()
	low := time.Now().Add(-time.Hour).Unix()
	top := time.Now().Unix()
	p.cur(85).tail = low
	p.cur(85).tailTop = top

	// A full page (100 ids) reads as incomplete: the cap cut the window.
	full := make([]int, 100)
	for i := range full {
		full[i] = 1000 + i
	}
	api.tail = full
	api.tailFull = true
	left, err := p.targeted(context.Background(), pool, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatalf("the targeted round reported work left: %d", left)
	}
	if p.cur(85).tail != low || p.cur(85).tailTop != top {
		t.Fatalf("a cut-short window moved its cursors: low=%d top=%d", p.cur(85).tail, p.cur(85).tailTop)
	}

	// The budget recovers and the window reads empty: it closes, the low
	// cursor jumps to the window's top, and no fresh window opens here.
	api.tail = nil
	api.tailFull = false
	if _, err := p.targeted(context.Background(), pool, time.Minute); err != nil {
		t.Fatal(err)
	}
	if p.cur(85).tail != top {
		t.Fatalf("a completed window left the low cursor at %d, want %d", p.cur(85).tail, top)
	}
	if p.cur(85).tailTop != 0 {
		t.Fatalf("a completed window kept its top stamp: %d", p.cur(85).tailTop)
	}
}
