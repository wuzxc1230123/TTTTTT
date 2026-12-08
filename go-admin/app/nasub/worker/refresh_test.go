package worker

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
)

// The event-driven refresh, against a fake pool API and an in-memory database.
// The machine the tests drive: round one is always the first full pass (no
// fingerprint yet), the steady state after it reads only the channels the
// log tail names and writes nothing that did not move, a moved fingerprint
// starts another pass, and a completed pass leaves the ids it never saw as
// the backlog a nil answer clears.

// refreshDBRun shares the -count=N trick of the store tests: every open of
// the in-memory library gets a fresh name.
var refreshDBRun atomic.Int64

func refreshDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), refreshDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Channel{}, &models.ChannelPlacement{}, &models.BillCheck{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// fillNames looks the owners up best effort; a bare table keeps the test
	// log clean of its "no such table" line.
	db.Exec("CREATE TABLE sys_user (user_id INTEGER PRIMARY KEY, username TEXT)")
	return db
}

func seedPlacement(t *testing.T, db *gorm.DB, channelID int, poolID int64, state string, newapiID *int) {
	t.Helper()
	if err := db.Create(&models.Channel{Id: channelID, WantStatus: 1, Name: fmt.Sprintf("ch%d", channelID)}).Error; err != nil {
		t.Fatalf("seed channel %d: %v", channelID, err)
	}
	if err := db.Create(&models.ChannelPlacement{ChannelId: channelID, PoolId: poolID, State: state, NewapiChannelId: newapiID}).Error; err != nil {
		t.Fatalf("seed placement %d/%d: %v", channelID, poolID, err)
	}
}

func idPtr(i int) *int { return &i }

// refreshAPI answers the calls the refresh makes; everything else would
// panic on the nil embedded interface, which is exactly the guard.
type refreshAPI struct {
	newapi.PoolAPI
	enabled, disabled int                     // the probe's counts
	tail              []int                   // the channel ids the consume-log tail answers
	tailFull          bool                    // the tail answers a FULL page (the cap cuts the window)
	tailErr           error                   // the tail read fails with this
	readErr           error                   // the by-id read fails with this
	rows              map[int]*newapi.Channel // by-id answers; nil = gone
	list              []newapi.ListedChannel  // the ENABLED pages the rotation walks
	listTotal         int                     // the enabled collection's total

	probeCalls, tailCalls, listCalls, idCalls int
}

func (f *refreshAPI) ChannelProbe(ctx context.Context, status int) (int, map[string]int, error) {
	f.probeCalls++
	// The counts mirror the fake state the way the site's would: the enabled
	// total is the enabled list's size (a disable shrinks it — the drift the
	// rotation lives on), the disabled total is whatever the test staged.
	switch status {
	case 1:
		return f.listTotal, map[string]int{"1": f.listTotal}, nil
	default:
		return f.disabled, map[string]int{"0": f.disabled}, nil
	}
}

func (f *refreshAPI) LogTailPage(ctx context.Context, start, end int64, page int) (newapi.LogTailPage, error) {
	f.tailCalls++
	if f.tailErr != nil {
		return newapi.LogTailPage{}, f.tailErr
	}
	// tailFull: every page answers a full one — the window reads as capped.
	if f.tailFull {
		return newapi.LogTailPage{ChannelIDs: f.tail, Total: int64(len(f.tail))}, nil
	}
	if page > 1 {
		return newapi.LogTailPage{Total: 0}, nil
	}
	return newapi.LogTailPage{ChannelIDs: f.tail, Total: int64(len(f.tail))}, nil
}

func (f *refreshAPI) Channel(ctx context.Context, id int) (newapi.Channel, error) {
	f.idCalls++
	if f.readErr != nil {
		return newapi.Channel{}, f.readErr
	}
	if c, ok := f.rows[id]; ok && c != nil {
		return *c, nil
	}
	return newapi.Channel{}, newapi.ErrNoChannel
}

func (f *refreshAPI) RecentEnabled(ctx context.Context, page int) ([]newapi.ListedChannel, int, error) {
	f.listCalls++
	if page > 1 {
		return nil, f.listTotal, nil
	}
	return f.list, f.listTotal, nil
}

func refreshPusher(t *testing.T, api *refreshAPI, poolID int64) (*Pusher, *connection.Pool) {
	t.Helper()
	pool := &connection.Pool{ID: poolID, Name: "t", QuotaPerUnit: 500000, API: api}
	set := connection.Fixed(pool)
	// 测试直接驱动 refreshPool(不经过 Run 的默认预算安装),预算自备;
	// 500 次覆盖一轮探针+尾随+点读与一次完整翻页绰绰有余。
	p := &Pusher{DB: refreshDB(t), Pools: func() *connection.Pools { return set },
		Every: time.Minute, stateRate: *budget(500)}
	return p, pool
}

func round(t *testing.T, p *Pusher, pool *connection.Pool) {
	t.Helper()
	if _, err := p.refreshPool(context.Background(), pool, time.Minute); err != nil {
		t.Fatalf("round: %v", err)
	}
}

func TestSteadyStateTouchesOnlySpentChannels(t *testing.T) {
	api := &refreshAPI{enabled: 10, disabled: 2, tail: []int{11},
		rows: map[int]*newapi.Channel{11: {ID: 11, Status: 1, UsedQuota: 500}}}
	p, pool := refreshPusher(t, api, 71)
	seedPlacement(t, p.DB, 500, 71, "created", idPtr(11)) // spent
	seedPlacement(t, p.DB, 501, 71, "created", idPtr(12)) // idle

	// Round one, the first full pass: the list carries both.
	api.list = []newapi.ListedChannel{
		{Channel: newapi.Channel{ID: 11, Status: 1, UsedQuota: 500}},
		{Channel: newapi.Channel{ID: 12, Status: 1, UsedQuota: 0}},
	}
	api.listTotal = 2
	round(t, p, pool)
	if api.listCalls != 1 {
		t.Fatalf("the pass paged the list %d times, want 1", api.listCalls)
	}
	var ch models.Channel
	if err := p.DB.First(&ch, "id = ?", 500).Error; err != nil {
		t.Fatal(err)
	}
	if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 500 {
		t.Fatalf("channel 500: quota = %v, want 500 after the pass", ch.CachedUsedQuota)
	}

	// Round two, the steady state: the tail named only channel 11, so only
	// it is read by id — the list is never paged again, channel 12 is never
	// asked for, and neither row is rewritten (nothing moved).
	idCallsAfterPass := api.idCalls
	round(t, p, pool)
	if api.listCalls != 1 {
		t.Fatalf("the targeted round paged the list %d times, want the pass's 1", api.listCalls)
	}
	if api.idCalls-idCallsAfterPass != 1 {
		t.Fatalf("read by id %d times this round, want 1 (only the spent channel)", api.idCalls-idCallsAfterPass)
	}
	ch = models.Channel{} // a First with a dest holding a pk adds that pk as a condition
	if err := p.DB.First(&ch, "id = ?", 501).Error; err != nil {
		t.Fatal(err)
	}
	if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 0 {
		t.Fatalf("channel 501: quota = %v, want the pass's 0 untouched", ch.CachedUsedQuota)
	}
}

func TestSnapshotGuardSkipsUnmovedRows(t *testing.T) {
	api := &refreshAPI{enabled: 10, disabled: 2, tail: []int{11},
		rows: map[int]*newapi.Channel{11: {ID: 11, Status: 1, UsedQuota: 500}}}
	p, pool := refreshPusher(t, api, 72)
	seedPlacement(t, p.DB, 500, 72, "created", idPtr(11))
	api.list = []newapi.ListedChannel{{Channel: newapi.Channel{ID: 11, Status: 1, UsedQuota: 500}}}
	api.listTotal = 1

	round(t, p, pool) // the first pass writes both the cache row and the snapshot
	var ch models.Channel
	if err := p.DB.First(&ch, "id = ?", 500).Error; err != nil {
		t.Fatal(err)
	}
	if ch.CachedUpdatedAt == nil || *ch.CachedUpdatedAt == 0 {
		t.Fatalf("the pass did not write the snapshot")
	}
	written := *ch.CachedUpdatedAt
	var pl models.ChannelPlacement
	if err := p.DB.Where("channel_id = ?", 500).First(&pl).Error; err != nil {
		t.Fatal(err)
	}
	stamped := pl.StateAt

	// The targeted round reads the same row: neither the placement cache nor
	// the snapshot is rewritten — the old rounds rewrote every row of every
	// pool each time, which is what a hundred-thousand-channel pool could
	// not have survived.
	time.Sleep(1100 * time.Millisecond) // the stamps are Unix seconds
	round(t, p, pool)
	ch = models.Channel{} // a First with a dest holding a pk adds that pk as a condition
	if err := p.DB.First(&ch, "id = ?", 500).Error; err != nil {
		t.Fatal(err)
	}
	if *ch.CachedUpdatedAt != written {
		t.Fatalf("snapshot rewritten on an idle round: %d -> %d", written, *ch.CachedUpdatedAt)
	}
	pl = models.ChannelPlacement{}
	if err := p.DB.Where("channel_id = ?", 500).First(&pl).Error; err != nil {
		t.Fatal(err)
	}
	if pl.StateAt != stamped {
		t.Fatalf("placement cache rewritten on an idle round: %d -> %d", stamped, pl.StateAt)
	}
}

func TestDriftTriggersFullPass(t *testing.T) {
	api := &refreshAPI{enabled: 10, disabled: 2, tail: []int{11},
		rows: map[int]*newapi.Channel{11: {ID: 11, Status: 1, UsedQuota: 500}}}
	p, pool := refreshPusher(t, api, 73)
	seedPlacement(t, p.DB, 500, 73, "created", idPtr(11))
	seedPlacement(t, p.DB, 501, 73, "created", idPtr(12))
	api.list = []newapi.ListedChannel{
		{Channel: newapi.Channel{ID: 11, Status: 1, UsedQuota: 500}},
		{Channel: newapi.Channel{ID: 12, Status: 1, UsedQuota: 100}},
	}
	api.listTotal = 2
	round(t, p, pool) // the first pass, no backlog (both were on the list)

	// The counts moved — someone added channels on the site (the enabled
	// total grows; ours keep their rows): the next round pages the whole
	// enabled list again and lands every row of ours it carries.
	api.list = []newapi.ListedChannel{
		{Channel: newapi.Channel{ID: 99, Status: 1, UsedQuota: 1}}, // not ours
		{Channel: newapi.Channel{ID: 11, Status: 1, UsedQuota: 700}},
		{Channel: newapi.Channel{ID: 12, Status: 1, UsedQuota: 300}},
	}
	api.listTotal = 3
	left, err := p.refreshPool(context.Background(), pool, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if api.listCalls != 2 {
		t.Fatalf("the list was paged %d times, want 2 (the pass and the drift pass)", api.listCalls)
	}
	if p.cur(73).pass != nil {
		t.Fatalf("the drift pass did not complete")
	}
	if left != 0 || len(p.cur(73).backlog) != 0 {
		t.Fatalf("left=%d backlog=%v, both ids were on the page", left, p.cur(73).backlog)
	}
	var ch models.Channel
	if err := p.DB.First(&ch, "id = ?", 500).Error; err != nil {
		t.Fatal(err)
	}
	if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 700 {
		t.Fatalf("channel 500: quota = %v, want the page's 700", ch.CachedUsedQuota)
	}
	ch = models.Channel{} // a First with a dest holding a pk adds that pk as a condition
	if err := p.DB.First(&ch, "id = ?", 501).Error; err != nil {
		t.Fatal(err)
	}
	if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 300 {
		t.Fatalf("channel 501: quota = %v, want 300", ch.CachedUsedQuota)
	}
}

func TestPassBacklogClearsDeletedChannelCache(t *testing.T) {
	api := &refreshAPI{enabled: 10, disabled: 2, tail: []int{11},
		rows: map[int]*newapi.Channel{11: {ID: 11, Status: 1, UsedQuota: 500}}}
	p, pool := refreshPusher(t, api, 74)
	seedPlacement(t, p.DB, 500, 74, "created", idPtr(11))
	seedPlacement(t, p.DB, 501, 74, "created", idPtr(12))
	api.list = []newapi.ListedChannel{{Channel: newapi.Channel{ID: 11, Status: 1, UsedQuota: 500}}}
	api.listTotal = 1

	// The pass covers the list but channel 12 was never on a page: it is
	// left as the backlog — deleted remotely, or shifted past a page.
	round(t, p, pool)
	if ids := p.cur(74).backlog; len(ids) != 1 || ids[0] != 12 {
		t.Fatalf("backlog = %v, want [12]", ids)
	}

	// The mop-up asks by id; new-api's "no such channel" is nil, which
	// clears the placement's cache row.
	api.rows[12] = nil
	if left, err := p.refreshPool(context.Background(), pool, time.Minute); err != nil || left != 0 {
		t.Fatalf("mop-up: left=%d err=%v", left, err)
	}
	var pl models.ChannelPlacement
	if err := p.DB.Where("channel_id = ?", 501).First(&pl).Error; err != nil {
		t.Fatal(err)
	}
	if len(pl.StateJson) != 0 || pl.StateAt == 0 {
		t.Fatalf("placement 501: cache row = %d bytes at %d, want cleared with a stamp", len(pl.StateJson), pl.StateAt)
	}
	if ids := p.cur(74).backlog; len(ids) != 0 {
		t.Fatalf("backlog after the mop-up = %v, want empty", ids)
	}
}

// diffCacheCall is the production sequence (plan the diff, commit the hashes)
// the deleted compat wrapper used to fold into one call.
func (p *Pusher) diffCacheCall(poolID int64, rows map[int]*newapi.Channel) map[int]*newapi.Channel {
	out, updates := p.planDiffCache(poolID, rows)
	p.commitDiffCache(poolID, updates)
	return out
}

func TestDiffCacheHashesMergeAcrossRounds(t *testing.T) {
	p := &Pusher{}
	poolID := int64(1)
	r1 := map[int]*newapi.Channel{11: {ID: 11, Status: 1, UsedQuota: 5}}
	r2 := map[int]*newapi.Channel{12: {ID: 12, Status: 1, UsedQuota: 9}}

	if changed := p.diffCacheCall(poolID, r1); len(changed) != 1 {
		t.Fatalf("first read: %d changed, want 1", len(changed))
	}
	if changed := p.diffCacheCall(poolID, r1); len(changed) != 0 {
		t.Fatalf("identical read: %d changed, want 0", len(changed))
	}
	// A multi-round pass reads a different slice each round: round two's
	// slice must not drop round one's hashes, or round three would rewrite
	// round one's rows for no reason.
	if changed := p.diffCacheCall(poolID, r2); len(changed) != 1 || changed[12] == nil {
		t.Fatalf("second slice: changed = %v, want only 12", changed)
	}
	if changed := p.diffCacheCall(poolID, r1); len(changed) != 0 {
		t.Fatalf("first slice again: %d changed, want 0 (its hash survived)", len(changed))
	}
	// A moved value is a change, and a nil row after it clears — the case
	// the old JSON-keyed guard silently dropped.
	moved := map[int]*newapi.Channel{11: {ID: 11, Status: 2, UsedQuota: 5}}
	if changed := p.diffCacheCall(poolID, moved); len(changed) != 1 {
		t.Fatalf("moved value: %d changed, want 1", len(changed))
	}
	if changed := p.diffCacheCall(poolID, map[int]*newapi.Channel{11: nil}); len(changed) != 1 || changed[11] != nil {
		t.Fatalf("gone after present: changed = %v, want a nil clear", changed)
	}
	if changed := p.diffCacheCall(poolID, map[int]*newapi.Channel{11: nil}); len(changed) != 0 {
		t.Fatalf("gone again: %d changed, want 0", len(changed))
	}
	// A first sight of nil (a restart, the cached row still holding the
	// channel) clears too — a fingerprint that never re-reads it must not
	// leave the stale row forever.
	fresh := &Pusher{}
	if changed := fresh.diffCacheCall(2, map[int]*newapi.Channel{7: nil}); len(changed) != 1 {
		t.Fatalf("first sight of gone: %d changed, want 1", len(changed))
	}
}
