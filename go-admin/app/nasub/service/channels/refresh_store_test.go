package channels

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/newapi"
)

// The store pieces the event-driven refresh leans on: the pool index (the
// light scan), the transactional cache rewrite, and the batched snapshot
// write with its status-0 passthrough and chunking.

var storeRefreshRun atomic.Int64

func refreshStoreDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), storeRefreshRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func seed(t *testing.T, db *gorm.DB, channelID int, poolID int64, state string, newapiID *int) {
	t.Helper()
	if err := db.Create(&models.Channel{Id: channelID, WantStatus: 1}).Error; err != nil {
		t.Fatalf("seed channel %d: %v", channelID, err)
	}
	if err := db.Create(&models.ChannelPlacement{ChannelId: channelID, PoolId: poolID, State: state, NewapiChannelId: newapiID}).Error; err != nil {
		t.Fatalf("seed placement %d/%d: %v", channelID, poolID, err)
	}
}

func np(i int) *int { return &i }

func TestPoolIndexAnswersCreatedWithIdsOnly(t *testing.T) {
	db := refreshStoreDB(t)
	seed(t, db, 500, 71, "created", np(11)) // ours, live
	seed(t, db, 501, 71, "pending", nil)    // not pushed yet: no id to match
	seed(t, db, 502, 71, "created", nil)    // created without an id never happens; excluded anyway
	seed(t, db, 503, 72, "created", np(13)) // another pool
	if err := db.Create(&models.Channel{Id: 504, WantStatus: 1}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.ChannelPlacement{ChannelId: 504, PoolId: 71, State: "created", NewapiChannelId: np(15)}).Error; err != nil {
		t.Fatal(err)
	}
	db.Exec("UPDATE nasub_channel_placement SET deleted_at = 1 WHERE channel_id = 504") // soft-deleted

	idx, err := PoolIndex(context.Background(), db, 71)
	if err != nil {
		t.Fatal(err)
	}
	if len(idx) != 1 || idx[0].ChannelID != 500 || idx[0].NewAPIID != 11 {
		t.Fatalf("index = %+v, want only the live created {500 11}", idx)
	}
}

func TestCacheStatesSetsAndClears(t *testing.T) {
	db := refreshStoreDB(t)
	seed(t, db, 500, 71, "created", np(11))

	if _, err := CacheStates(context.Background(), db, 71, map[int]*newapi.Channel{
		11: {ID: 11, Status: 1, UsedQuota: 500},
	}); err != nil {
		t.Fatal(err)
	}
	var pl models.ChannelPlacement
	if err := db.Where("channel_id = ?", 500).First(&pl).Error; err != nil {
		t.Fatal(err)
	}
	if len(pl.StateJson) == 0 || pl.StateAt == 0 {
		t.Fatalf("cache row not stored (json %d bytes, at %d)", len(pl.StateJson), pl.StateAt)
	}

	// A nil row — new-api no longer has the channel — clears it.
	if _, err := CacheStates(context.Background(), db, 71, map[int]*newapi.Channel{11: nil}); err != nil {
		t.Fatal(err)
	}
	pl = models.ChannelPlacement{}
	if err := db.Where("channel_id = ?", 500).First(&pl).Error; err != nil {
		t.Fatal(err)
	}
	if len(pl.StateJson) != 0 || pl.StateAt == 0 {
		t.Fatalf("cache row = %d bytes at %d, want cleared with a stamp", len(pl.StateJson), pl.StateAt)
	}
}

func TestWriteSnapshotsBatchAndStatusZeroKeepsColumn(t *testing.T) {
	db := refreshStoreDB(t)
	// 510 channels: one more than a snapshot batch, so the call splits into
	// two statements and both must land.
	const n = 510
	for i := 1; i <= n; i++ {
		if err := db.Create(&models.Channel{Id: i, WantStatus: 1}).Error; err != nil {
			t.Fatalf("seed channel %d: %v", i, err)
		}
	}
	if err := db.Exec("UPDATE nasub_channel SET cached_status = 1, cached_used_quota = 100").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE nasub_channel SET models_synced = 'keep-me' WHERE id = 1").Error; err != nil {
		t.Fatal(err)
	}
	rows := make([]SnapshotRow, n)
	for i := range rows {
		rows[i] = SnapshotRow{ChannelID: i + 1, Snapshot: Snapshot{Status: 2, UsedQuota: int64(7 * (i + 1)), Models: "m-a,m-b"}}
	}
	// Status 0 on the first row: "could not tell" must keep the column's
	// last known value instead of flipping the channel out of the enabled
	// filter. Empty Models there exercises the same keep semantics for
	// models_synced (a read without models must not clobber the column).
	rows[0].Snapshot.Status = 0
	rows[0].Snapshot.Models = ""
	rows[1].Snapshot.Models = "m-x"

	if err := WriteSnapshots(context.Background(), db, rows); err != nil {
		t.Fatal(err)
	}
	var ch models.Channel
	if err := db.First(&ch, "id = ?", 1).Error; err != nil {
		t.Fatal(err)
	}
	if ch.CachedStatus == nil || *ch.CachedStatus != 1 {
		t.Fatalf("channel 1: status = %v, want the kept 1 (status 0 is unknown, not disabled)", ch.CachedStatus)
	}
	if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 100 {
		// 只向前：存量 100 高于本轮读数 7（轻量/部分读的合计会短暂偏低），
		// 低读数不得打回高金额读数。
		t.Fatalf("channel 1: quota = %v, want the kept 100 (only-forward)", ch.CachedUsedQuota)
	}
	if ch.ModelsSynced != "keep-me" {
		t.Fatalf("channel 1: models_synced = %q, want the kept keep-me (empty models is unknown, not clear)", ch.ModelsSynced)
	}
	for _, id := range []int{2, 250, 500, 510} {
		ch = models.Channel{}
		if err := db.First(&ch, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		if ch.CachedStatus == nil || *ch.CachedStatus != 2 {
			t.Fatalf("channel %d: status = %v, want 2", id, ch.CachedStatus)
		}
		// 只向前：存量 100 与本轮读数 7*id 取大——id=2 的读数 14 低于存量，
		// 保持 100；id≥250 的读数高于存量，正常覆盖。
		want := float64(7 * id)
		if want < 100 {
			want = 100
		}
		if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != want {
			t.Fatalf("channel %d: quota = %v, want %v", id, ch.CachedUsedQuota, want)
		}
		if id == 2 { // the one row that carried its own models this round
			if ch.ModelsSynced != "m-x" {
				t.Fatalf("channel 2: models_synced = %q, want m-x", ch.ModelsSynced)
			}
			continue
		}
		if ch.ModelsSynced != "m-a,m-b" {
			t.Fatalf("channel %d: models_synced = %q, want m-a,m-b", id, ch.ModelsSynced)
		}
		if ch.CachedUpdatedAt == nil || *ch.CachedUpdatedAt == 0 {
			t.Fatalf("channel %d: updated_at not stamped", id)
		}
	}
	// And the single-row form the write paths use keeps its behavior（消耗列
	// 仍只向前：99 低于存量 100，状态正常覆盖、金额保持）。
	if err := WriteSnapshots(context.Background(), db, []SnapshotRow{{ChannelID: 3, Snapshot: Snapshot{Status: 1, UsedQuota: 99}}}); err != nil {
		t.Fatal(err)
	}
	ch = models.Channel{}
	if err := db.First(&ch, "id = ?", 3).Error; err != nil {
		t.Fatal(err)
	}
	if ch.CachedStatus == nil || *ch.CachedStatus != 1 || *ch.CachedUsedQuota != 100 {
		t.Fatalf("channel 3: %v/%v, want 1/100 (only-forward)", ch.CachedStatus, ch.CachedUsedQuota)
	}
}

func TestStaleDisabledSuppressesDisabledAndDeleted(t *testing.T) {
	db := refreshStoreDB(t)
	seed(t, db, 600, 91, "created", np(21)) // disabled long ago (snapshot)
	seed(t, db, 601, 91, "created", np(22)) // disabled just now (within horizon: NOT suppressed)
	seed(t, db, 602, 91, "created", np(23)) // deleted (cache cleared) long ago
	seed(t, db, 603, 91, "created", np(24)) // enabled: never suppressed
	horizon := time.Now().Add(-20 * 60).Unix()
	db.Exec("UPDATE nasub_channel SET cached_status = 3, cached_updated_at = ? WHERE id = 600", horizon-10)
	db.Exec("UPDATE nasub_channel SET cached_status = 2, cached_updated_at = ? WHERE id = 601", horizon+60)
	db.Exec("UPDATE nasub_channel_placement SET state_json = NULL, state_at = ? WHERE channel_id = 602", horizon-10)
	db.Exec("UPDATE nasub_channel SET cached_status = 1, cached_updated_at = ? WHERE id = 603", horizon-10)

	stale, err := StaleDisabledIDs(context.Background(), db, 91, horizon)
	if err != nil {
		t.Fatal(err)
	}
	if !stale[21] || stale[22] || !stale[23] || stale[24] {
		t.Fatalf("stale = %v, want {21 deleted-confirm, 23 old-disabled}; not 22 fresh, not 24 enabled", stale)
	}
}

func TestCacheStatesBatchesOver500Rows(t *testing.T) {
	db := refreshStoreDB(t)
	rows := make(map[int]*newapi.Channel, 520)
	for i := 1; i <= 520; i++ {
		seed(t, db, 1000+i, 95, "created", np(i))
		rows[i] = &newapi.Channel{ID: i, Status: 1, UsedQuota: int64(i * 10)}
	}
	if _, err := CacheStates(context.Background(), db, 95, rows); err != nil {
		t.Fatalf("batched CacheStates: %v", err)
	}
	for _, id := range []int{1, 250, 500, 501, 520} {
		var pl models.ChannelPlacement
		if err := db.Where("channel_id = ?", 1000+id).First(&pl).Error; err != nil {
			t.Fatalf("read %d: %v", id, err)
		}
		c, err := CachedRow(Placement{NewAPIID: id, Cached: pl.StateJson, CachedAt: pl.StateAt})
		if err != nil || c == nil || c.UsedQuota != int64(id*10) {
			t.Fatalf("row %d: got %+v err=%v, want UsedQuota=%d", id, c, err, id*10)
		}
	}
}

func TestCacheStatesKeepsPublicationForGoneRows(t *testing.T) {
	db := refreshStoreDB(t)
	seed(t, db, 700, 97, "created", np(31))
	seed(t, db, 701, 97, "created", np(32))

	// 远端行的 other_info.supplier_publication 被摘出来留存；没说上架的行清残留。
	if _, err := CacheStates(context.Background(), db, 97, map[int]*newapi.Channel{
		31: {ID: 31, Status: 1, OtherInfo: `{"supplier_publication":{"state":"config_invalid","note_code":"multi_key_publication_unsupported"}}`},
		32: {ID: 32, Status: 1},
	}); err != nil {
		t.Fatal(err)
	}
	var pl models.ChannelPlacement
	if err := db.Where("channel_id = ?", 700).First(&pl).Error; err != nil {
		t.Fatal(err)
	}
	if pl.CachedPublication != `{"supplier_publication":{"state":"config_invalid","note_code":"multi_key_publication_unsupported"}}` {
		t.Fatalf("cached_publication = %s, want the rewrapped payload", pl.CachedPublication)
	}
	pl = models.ChannelPlacement{}
	if err := db.Where("channel_id = ?", 701).First(&pl).Error; err != nil {
		t.Fatal(err)
	}
	if pl.CachedPublication != "" {
		t.Fatalf("channel 701 cached_publication = %q, want cleared", pl.CachedPublication)
	}

	// 渠道被站点删除（nil 行）：state_json 清 NULL，上架状态保留——失联页明细靠它。
	if _, err := CacheStates(context.Background(), db, 97, map[int]*newapi.Channel{31: nil, 32: nil}); err != nil {
		t.Fatal(err)
	}
	pl = models.ChannelPlacement{}
	if err := db.Where("channel_id = ?", 700).First(&pl).Error; err != nil {
		t.Fatal(err)
	}
	if len(pl.StateJson) != 0 {
		t.Fatalf("gone row: state_json = %d bytes, want cleared", len(pl.StateJson))
	}
	if pl.CachedPublication == "" {
		t.Fatal("gone row: cached_publication cleared, want the kept payload")
	}
	pl = models.ChannelPlacement{}
	if err := db.Where("channel_id = ?", 701).First(&pl).Error; err != nil {
		t.Fatal(err)
	}
	if pl.CachedPublication != "" {
		t.Fatalf("gone row 701: cached_publication = %q, want still empty", pl.CachedPublication)
	}
}

func TestPublicationPayload(t *testing.T) {
	if got := publicationPayload(nil); got != nil {
		t.Fatalf("empty raw → %s, want nil", got)
	}
	if got := publicationPayload([]byte(`{"other_info":"not-json"}`)); got != nil {
		t.Fatalf("unreadable other_info → %s, want nil", got)
	}
	if got := publicationPayload([]byte(`{"other_info":"{\"supplier_publication\":null}"}`)); got != nil {
		t.Fatalf("null publication → %s, want nil", got)
	}
	if got := publicationPayload([]byte(`{"other_info":"{\"status_reason\":\"x\"}"}`)); got != nil {
		t.Fatalf("row without publication → %s, want nil", got)
	}
	if got := publicationPayload([]byte(`{"other_info":"{\"supplier_publication\":{\"state\":\"published\"}}"}`)); string(got) != `{"supplier_publication":{"state":"published"}}` {
		t.Fatalf("publication → %s, want the rewrapped payload", got)
	}
}
