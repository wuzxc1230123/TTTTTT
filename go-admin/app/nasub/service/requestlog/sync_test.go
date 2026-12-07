package requestlog

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/newapi"
)

// 请求日志同步的窗口协议，打在内存 sqlite 上：窗口怎么排、行怎么筛、
// 游标怎么和行一起落库、重读怎么去重、重启怎么续上、超出保留期怎么丢。
var dbRun atomic.Int64

const (
	day         = 24 * 3600
	testKeepSec = DefaultKeepDays * day     // the retention as configured by default
	testKeep    = testKeepSec * time.Second // Keep is a time.Duration: seconds, not nanoseconds
)

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), dbRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.RequestLog{}, &models.RequestLogCursor{},
		&models.Supply{}, &models.Channel{}, &models.ChannelPlacement{}, &models.ChannelGroup{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Exec(`CREATE TABLE sys_user (user_id INTEGER PRIMARY KEY, username TEXT, create_by INTEGER)`).Error; err != nil {
		t.Fatalf("create sys_user: %v", err)
	}
	return db
}

// fixedIndex answers a fixed site-channel mapping, so the tests need no
// channel rows unless they test the lookup itself.
func fixedIndex(refs map[int]ChannelRef) func(context.Context, int64, int) (ChannelRef, bool, error) {
	return func(_ context.Context, _ int64, remoteID int) (ChannelRef, bool, error) {
		r, ok := refs[remoteID]
		return r, ok, nil
	}
}

var ours = ChannelRef{ChannelID: 10001, SupplyID: 3, OwnerUserID: 9}

func newSyncer(db *gorm.DB, now int64, backfill time.Duration) *Syncer {
	return &Syncer{DB: db, Keep: testKeep, Backfill: backfill,
		Lookup: fixedIndex(map[int]ChannelRef{5: ours}),
		Now:    func() time.Time { return time.Unix(now, 0) }}
}

func countRows(t *testing.T, db *gorm.DB) (int64, int64) {
	t.Helper()
	var n, dup int64
	db.Model(&models.RequestLog{}).Count(&n)
	// 同一 (pool, created_at, log_id) 只会有一行：主键挡住第二份。
	db.Raw(`SELECT COUNT(*) FROM (SELECT pool_id, created_at, log_id FROM nasub_request_log
		GROUP BY pool_id, created_at, log_id HAVING COUNT(*) > 1)`).Scan(&dup)
	return n, dup
}

func cursorOf(t *testing.T, db *gorm.DB, poolID int64) models.RequestLogCursor {
	t.Helper()
	var c models.RequestLogCursor
	if err := db.Where("pool_id = ?", poolID).First(&c).Error; err != nil {
		t.Fatalf("read cursor: %v", err)
	}
	return c
}

func consume(id, at int64) newapi.LogRow {
	return newapi.LogRow{ID: id, CreatedAt: at, Type: models.RequestLogConsume, ChannelID: 5,
		ModelName: "gpt-x", Quota: 500, PromptTokens: 10, CompletionTokens: 5, UseTime: 2}
}

func TestPlanFirstWindowAndSteadyState(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	const now = 1_800_000_000
	s := newSyncer(db, now, 0)

	p, err := s.Plan(ctx, 7, now)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	// 首次同步、不回填：从「现在」起记，窗口 = [游标 − 重叠, 现在 − 结算期)
	if p.CatchUp || p.Lo != now-settle-overlap || p.Hi != now-settle {
		t.Fatalf("first window = %+v, want [%d, %d) steady", p, now-settle-overlap, now-settle)
	}
	// 一个没读全也不该动的空窗口：读全了才把游标推到窗口尾
	if n, err := s.Commit(ctx, 7, p, 0, true, false); err != nil || n != 0 {
		t.Fatalf("commit empty window: n=%d err=%v", n, err)
	}
	if c := cursorOf(t, db, 7); c.CursorAt != now-settle {
		t.Fatalf("cursor after empty window = %d, want %d", c.CursorAt, now-settle)
	}

	// 下一轮：窗口尾随前进（上界 = 新的现在 − 结算期），起点 = 上一轮游标
	// 回退一个重叠期。
	s.Now = func() time.Time { return time.Unix(now+10, 0) }
	p, err = s.Plan(ctx, 7, now+10)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if p.CatchUp || p.Lo != now-settle-overlap || p.Hi != now+10-settle {
		t.Fatalf("second window = %+v, want [%d, %d)", p, now-settle-overlap, now+10-settle)
	}
}

func TestPlanResumesSavedCursorAndBackfillsOnlyNewPools(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	const now = 1_800_000_000

	// 同步过的站点：库里留着游标。重启后（进程里没有内存状态）必须接着
	// 库里的游标读，而不是当成新站点从「现在」起记——那会跳过停机那一段。
	if err := db.Create(&models.RequestLogCursor{PoolId: 7, CursorAt: now - 3600}).Error; err != nil {
		t.Fatalf("seed cursor: %v", err)
	}
	s := newSyncer(db, now, 0)
	p, err := s.Plan(ctx, 7, now)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	// 落后一小时 = 超过一个窗口：回填模式，读最老的一段。
	if !p.CatchUp || p.Lo != now-3600-overlap || p.Hi != p.Lo+maxWindow {
		t.Fatalf("resumed window = %+v, want catch-up from %d", p, now-3600-overlap)
	}

	// 从没同步过的站点才回填：首窗口起点 = 现在 − 回填天数。
	s = newSyncer(db, now, 24*time.Hour)
	p, err = s.Plan(ctx, 8, now)
	if err != nil {
		t.Fatalf("plan new pool: %v", err)
	}
	if !p.CatchUp || p.Lo != now-settle-day-overlap {
		t.Fatalf("new pool window = %+v, want a backfill starting one day back (less the overlap)", p)
	}

	// 已有游标的站点即使配置了回填也不重放：游标赢。
	p, err = s.Plan(ctx, 7, now)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if p.Lo != now-3600-overlap {
		t.Fatalf("saved pool replayed its backfill: %+v", p)
	}
}

func TestPlanDropsWhatFellBeyondTheRetention(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	const now = 1_800_000_000
	// 停机 40 天：中间 10 天超出了保留期，直接丢弃，从保留期起点接着读。
	if err := db.Create(&models.RequestLogCursor{PoolId: 7, CursorAt: now - 40*day}).Error; err != nil {
		t.Fatalf("seed cursor: %v", err)
	}
	s := newSyncer(db, now, 0)
	p, err := s.Plan(ctx, 7, now)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	// 窗口起点被夹在保留期起点上（重叠期无处可退：更早的行已经不属于保留范围）。
	if p.Lo != now-settle-testKeepSec || p.Hi-p.Lo > maxWindow && !p.CatchUp {
		t.Fatalf("window = %+v, want it to start at the retention's start %d and catch up", p, now-settle-testKeepSec)
	}
	if _, err := s.Commit(ctx, 7, p, 0, true, false); err != nil {
		t.Fatalf("commit: %v", err)
	}
	c := cursorOf(t, db, 7)
	if c.DiscardedFrom != now-40*day || c.DiscardedTo != now-settle-testKeepSec {
		t.Fatalf("discarded gap = [%d, %d), want [%d, %d)", c.DiscardedFrom, c.DiscardedTo, now-40*day, now-settle-testKeepSec)
	}
}

func TestTakeKeepsOnlyTheOwnedConsumeRows(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	const now = 1_800_000_000
	s := newSyncer(db, now, 0)
	p, err := s.Plan(ctx, 7, now)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	rows := []newapi.LogRow{
		consume(1, now-100),
		{ID: 2, CreatedAt: now - 90, Type: newapi.LogTypeError, ChannelID: 5, ModelName: "gpt-x"},      // 错误日志：不是请求的用量
		{ID: 3, CreatedAt: now - 85, Type: newapi.LogTypeRefund, ChannelID: 5, ModelName: "gpt-x"},     // 退款：记账，不是请求
		{ID: 4, CreatedAt: now - 80, Type: newapi.LogTypeTopup, ChannelID: 5},                          // 充值日志
		{ID: 5, CreatedAt: now - 70, Type: models.RequestLogConsume, ChannelID: 77},                    // 站点上别人的渠道：没有归属
		{ID: 6, CreatedAt: now - 60, Type: newapi.LogTypeSystem, ChannelID: 5},                         // 系统日志
		{ID: 7, CreatedAt: now - 50, Type: models.RequestLogConsume, ChannelID: 5, ModelName: "gpt-x"}, // 归属人的消费日志
		{ID: 8, CreatedAt: now - testKeepSec - 100, Type: models.RequestLogConsume, ChannelID: 5},      // 早于保留期
	}
	for _, r := range rows {
		if err := s.Take(ctx, 7, r); err != nil {
			t.Fatalf("take %d: %v", r.ID, err)
		}
	}
	n, err := s.Commit(ctx, 7, p, 0, true, false)
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if n != 2 {
		t.Fatalf("stored %d rows, want the 2 consume rows of this system's channel", n)
	}
	var got []models.RequestLog
	if err := db.Order("created_at").Find(&got).Error; err != nil {
		t.Fatalf("read rows: %v", err)
	}
	if len(got) != 2 || got[0].OwnerUserId != 9 || got[0].SupplyId != 3 || got[0].ChannelId != 10001 ||
		got[0].PoolId != 7 || got[0].LogId != 1 || got[0].Type != models.RequestLogConsume ||
		got[0].Quota != 500 || got[0].PromptTokens != 10 || got[0].CompletionTokens != 5 || got[0].UseTime != 2 ||
		got[1].LogId != 7 {
		t.Fatalf("stored rows = %+v", got)
	}
	if c := cursorOf(t, db, 7); c.CursorAt != now-settle || c.LastRows != 2 || c.LastError != "" {
		t.Fatalf("cursor = %+v", c)
	}

	// 重读重叠段（下一轮的窗口起点回退 120 秒，这几行会再来一次）：主键
	// 挡掉第二份，新行数为 0。
	s.Now = func() time.Time { return time.Unix(now+10, 0) }
	p, err = s.Plan(ctx, 7, now+10)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	for _, r := range rows {
		if err := s.Take(ctx, 7, r); err != nil {
			t.Fatalf("take %d: %v", r.ID, err)
		}
	}
	n, err = s.Commit(ctx, 7, p, 0, true, false)
	if err != nil || n != 0 {
		t.Fatalf("re-read commit: n=%d err=%v, want nothing new", n, err)
	}
	if total, dup := countRows(t, db); total != 2 || dup != 0 {
		t.Fatalf("after re-read: %d rows (%d duplicated), want 2 and none", total, dup)
	}
}

func TestCommitCheckpointAndSiteClock(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	const now = 1_800_000_000

	// 中断的窗口：存档点 = 已读到的最旧时间 − 1（流是从新到旧的）。
	s := newSyncer(db, now, 0)
	p, _ := s.Plan(ctx, 7, now)
	for _, at := range []int64{now - 60, now - 100, now - 140} {
		if err := s.Take(ctx, 7, consume(at, at)); err != nil {
			t.Fatalf("take: %v", err)
		}
	}
	if _, err := s.Commit(ctx, 7, p, 0, false, false); err != nil {
		t.Fatalf("commit partial: %v", err)
	}
	if c := cursorOf(t, db, 7); c.CursorAt != now-140-1 {
		t.Fatalf("partial cursor = %d, want %d", c.CursorAt, now-141)
	}
	if n, _ := countRows(t, db); n != 3 {
		t.Fatalf("a broken-off window must still store what it read, got %d rows", n)
	}

	// 站点时钟比我们慢：游标最多推到站点时钟 − 结算期，不能越过它——否则
	// 站点稍后写进「已读窗口」的行会被永久跳过。
	s.Now = func() time.Time { return time.Unix(now+200, 0) }
	p, _ = s.Plan(ctx, 7, now+200)
	if p.CatchUp {
		t.Fatalf("window = %+v, want steady (the cursor is seconds behind)", p)
	}
	if err := s.Take(ctx, 7, consume(9, now+100)); err != nil {
		t.Fatalf("take: %v", err)
	}
	if _, err := s.Commit(ctx, 7, p, now, true, false); err != nil { // 站点说现在是 now
		t.Fatalf("commit: %v", err)
	}
	if c := cursorOf(t, db, 7); c.CursorAt != now-settle {
		t.Fatalf("cursor = %d, want the site clock less the settle (%d)", c.CursorAt, now-settle)
	}
}

func TestCommitMovesPastAWindowTheSiteCannotGetThrough(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	const now = 1_800_000_000
	s := newSyncer(db, now, 0)

	// 第一轮读全：游标落在窗口尾。
	p, _ := s.Plan(ctx, 7, now)
	if _, err := s.Commit(ctx, 7, p, 0, true, false); err != nil {
		t.Fatalf("commit: %v", err)
	}
	c := cursorOf(t, db, 7).CursorAt

	// 十分钟后流断在一行上：读到的两行都不比游标新（都在重叠段里）。存档点
	// 只能落在已读到的最旧一行，再读一遍还是断在这里——游标永远停在这一点。
	s.Now = func() time.Time { return time.Unix(now+600, 0) }
	p, _ = s.Plan(ctx, 7, now+600)
	for _, r := range []newapi.LogRow{consume(9, c-1), consume(8, c-2)} {
		if err := s.Take(ctx, 7, r); err != nil {
			t.Fatalf("take: %v", err)
		}
	}
	// 流是从新到旧的，走到了游标下面：游标之后的行已经全部读到，按读全算。
	// 站点时钟的上限照旧（站点说现在是 now + 300）。
	if _, err := s.Commit(ctx, 7, p, now+300, false, false); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if got := cursorOf(t, db, 7).CursorAt; got != now+300-settle {
		t.Fatalf("cursor = %d, want as far as the site's clock allows (%d), not stuck at %d", got, now+300-settle, c)
	}

	// 读到的行里有比游标新的：照常存档在已读到的最旧一行上，下一轮接着读。
	c = cursorOf(t, db, 7).CursorAt
	s.Now = func() time.Time { return time.Unix(now+1200, 0) }
	p, _ = s.Plan(ctx, 7, now+1200)
	for _, r := range []newapi.LogRow{consume(7, now+1100), consume(6, now+900)} {
		if err := s.Take(ctx, 7, r); err != nil {
			t.Fatalf("take: %v", err)
		}
	}
	if _, err := s.Commit(ctx, 7, p, 0, false, false); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if got := cursorOf(t, db, 7).CursorAt; got != now+900-1 || got <= c {
		t.Fatalf("cursor = %d, want the checkpoint at the oldest read row − 1 (%d)", got, now+899)
	}
}

func TestCommitClearsAnUnsupportedMark(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	const now = 1_800_000_000
	if err := MarkUnsupported(ctx, db, 7, nil); err != nil {
		t.Fatalf("mark: %v", err)
	}
	// 站点后来有了导出（重启后重新探明）：一次成功的提交撤掉这个标记，游标行
	// 不再对一个正常同步的站点说「不支持」。
	s := newSyncer(db, now, 0)
	p, _ := s.Plan(ctx, 7, now)
	if _, err := s.Commit(ctx, 7, p, 0, true, false); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if c := cursorOf(t, db, 7); c.Unsupported || c.LastError != "" || c.CursorAt != now-settle {
		t.Fatalf("cursor = %+v, want the mark gone and the cursor at the window's end", c)
	}
}

func TestSiteWithoutLogIdsGetsSyntheticKeys(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	const now = 1_800_000_000
	s := newSyncer(db, now, 0)
	p, _ := s.Plan(ctx, 7, now)
	same := newapi.LogRow{CreatedAt: now - 100, Type: models.RequestLogConsume, ChannelID: 5, ModelName: "gpt-x", Quota: 7}
	other := same
	other.Quota = 8
	for _, r := range []newapi.LogRow{same, same, other} { // 同一行读两遍 + 一行内容不同
		if err := s.Take(ctx, 7, r); err != nil {
			t.Fatalf("take: %v", err)
		}
	}
	if _, err := s.Commit(ctx, 7, p, 0, true, false); err != nil {
		t.Fatalf("commit: %v", err)
	}
	var got []models.RequestLog
	if err := db.Order("log_id").Find(&got).Error; err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(got) != 2 || got[0].LogId >= 0 || got[1].LogId >= 0 || got[0].LogId == got[1].LogId {
		t.Fatalf("id-less rows = %+v, want two distinct negative keys", got)
	}
}

func TestFailHalvesTheWindowAndNotesTheReason(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	const now = 1_800_000_000
	// 落后两小时：回填模式，窗口上限是 maxWindow。
	if err := db.Create(&models.RequestLogCursor{PoolId: 7, CursorAt: now - 7200}).Error; err != nil {
		t.Fatalf("seed cursor: %v", err)
	}
	s := newSyncer(db, now, 0)
	p, _ := s.Plan(ctx, 7, now)
	if p.Hi-p.Lo != maxWindow {
		t.Fatalf("window = %d s, want %d", p.Hi-p.Lo, maxWindow)
	}
	s.Fail(ctx, 7, errors.New("new-api GET /api/log/export: stream: unexpected EOF"))
	p, _ = s.Plan(ctx, 7, now)
	if p.Hi-p.Lo != maxWindow/2 {
		t.Fatalf("window after a failure = %d s, want %d", p.Hi-p.Lo, maxWindow/2)
	}
	if c := cursorOf(t, db, 7); c.CursorAt != now-7200 || c.LastError == "" {
		t.Fatalf("a failure must keep the cursor and record why: %+v", c)
	}
	// 成功一轮后窗口放回一档，错误清掉。
	if _, err := s.Commit(ctx, 7, p, 0, true, false); err != nil {
		t.Fatalf("commit: %v", err)
	}
	p, _ = s.Plan(ctx, 7, now)
	if p.Hi-p.Lo != maxWindow || cursorOf(t, db, 7).LastError != "" {
		t.Fatalf("after a good window: window %d, cursor %+v", p.Hi-p.Lo, cursorOf(t, db, 7))
	}
}

func TestChannelLookupResolvesTheOwnerOfAnythingPushed(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	sp := 3
	ch := func(id int, state string, deleted int64, remote *int) {
		t.Helper()
		c := models.Channel{Id: id, OwnerUserId: 9, SupplyId: &sp, Name: fmt.Sprintf("ch%d", id)}
		if err := db.Create(&c).Error; err != nil {
			t.Fatalf("seed channel %d: %v", id, err)
		}
		if err := db.Create(&models.ChannelPlacement{ChannelId: id, PoolId: 7, State: state, NewapiChannelId: remote}).Error; err != nil {
			t.Fatalf("seed placement %d: %v", id, err)
		}
		if deleted != 0 {
			if err := db.Exec("UPDATE nasub_channel_placement SET deleted_at = ? WHERE channel_id = ?", deleted, id).Error; err != nil {
				t.Fatalf("soft-delete placement %d: %v", id, err)
			}
		}
	}
	ch(101, models.PlacementCreated, 0, idPtr(101)) // 在站点上
	ch(102, models.PlacementPending, 0, nil)        // 还没推上去：站点那头没有它，也没有站点 id
	ch(103, models.PlacementCreated, 1, idPtr(103)) // 投放行已软删：渠道从站点（或本系统）移走了，归属人还是它
	ch(104, models.PlacementCreated, 0, idPtr(104)) // 渠道行已软删
	if err := db.Exec("UPDATE nasub_channel SET deleted_at = ? WHERE id = ?", int64(1700000000000), 104).Error; err != nil {
		t.Fatalf("soft-delete channel 104: %v", err)
	}

	for _, id := range []int{101, 103, 104} {
		ref, ok, err := ChannelLookup(ctx, db, 7, id)
		if err != nil || !ok || ref != (ChannelRef{ChannelID: int64(id), SupplyID: 3, OwnerUserID: 9}) {
			t.Fatalf("lookup %d = %+v %v %v", id, ref, ok, err)
		}
	}
	for _, id := range []int{102, 999} {
		if _, ok, err := ChannelLookup(ctx, db, 7, id); err != nil || ok {
			t.Fatalf("lookup %d = ok %v err %v, want not found", id, ok, err)
		}
	}
	// 同一个站点 id 换了渠道（旧投放行删掉、新投放行接管）：在的那行说了算。
	if err := db.Create(&models.Channel{Id: 105, OwnerUserId: 12, SupplyId: &sp, Name: "ch105"}).Error; err != nil {
		t.Fatalf("seed channel 105: %v", err)
	}
	if err := db.Create(&models.ChannelPlacement{ChannelId: 105, PoolId: 7, State: models.PlacementCreated, NewapiChannelId: idPtr(103)}).Error; err != nil {
		t.Fatalf("seed the placement that took over 103: %v", err)
	}
	if ref, ok, err := ChannelLookup(ctx, db, 7, 103); err != nil || !ok || ref.ChannelID != 105 || ref.OwnerUserID != 12 {
		t.Fatalf("a handed-on site id = %+v %v %v, want the live placement's owner", ref, ok, err)
	}
}

func idPtr(i int) *int { return &i }
