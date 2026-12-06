package channels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/syncinfra"
)

// 真库上的缓存批次与快照批次（NASUB_TEST_MYSQL_DSN 指向库名含 test / scratch
// 的一次性库时才跑）。sqlite 跳过了批次事务里那条 SELECT ... FOR UPDATE，
// JSON 列与 CASE 批量更新的绑定也只在 MySQL 上成立：带门禁的缓存写与快照
// 写在真库上各走一遍——写进去、读回来、重放零行、失租被挡。
//
//	NASUB_TEST_MYSQL_DSN='root:pass@tcp(127.0.0.1:3306)/nasub_scratch' \
//	  go test ./app/nasub/service/channels/ -run TestFencedCacheWritesOnMySQL -count=1 -v
func TestFencedCacheWritesOnMySQL(t *testing.T) {
	dsn := os.Getenv("NASUB_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set NASUB_TEST_MYSQL_DSN to a scratch database to run this")
	}
	if lower := strings.ToLower(dsn); !strings.Contains(lower, "test") && !strings.Contains(lower, "scratch") {
		t.Fatalf("refusing to run: the database name must hold \"test\" or \"scratch\" (rows here are deleted)")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if db.Dialector.Name() != "mysql" {
		t.Fatalf("dialect = %s, want mysql", db.Dialector.Name())
	}
	ctx := context.Background()
	if err := db.AutoMigrate(&models.WorkerLease{}, &models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	empty := func() {
		for _, tbl := range []string{"nasub_channel_placement", "nasub_channel", "nasub_worker_lease"} {
			if err := db.Exec("DELETE FROM `" + tbl + "`").Error; err != nil {
				t.Fatalf("empty %s: %v", tbl, err)
			}
		}
	}
	empty()
	t.Cleanup(empty)

	holder := syncinfra.NewLeaseGuard(db)
	if ok, err := holder.Claim(ctx); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	demoted := syncinfra.NewLeaseGuard(db)
	seed(t, db, 500, 63, "created", np(51))
	seed(t, db, 501, 63, "created", np(52))

	// cached answers what the cache holds per new-api id: "51:9/h,52:8/h" —
	// the row's quota, and h when its hash was stored with it.
	cached := func() string {
		t.Helper()
		var pls []models.ChannelPlacement
		if err := db.Where("pool_id = ?", 63).Order("newapi_channel_id").Find(&pls).Error; err != nil {
			t.Fatalf("read the placements: %v", err)
		}
		out := make([]string, 0, len(pls))
		for _, pl := range pls {
			if len(pl.StateJson) == 0 {
				out = append(out, fmt.Sprintf("%d:-", *pl.NewapiChannelId))
				continue
			}
			var c newapi.Channel
			if err := json.Unmarshal(pl.StateJson, &c); err != nil {
				t.Fatalf("placement %d holds %q, not a cached row: %v", *pl.NewapiChannelId, pl.StateJson, err)
			}
			mark := "-"
			if pl.StateHash != nil {
				mark = "h"
			}
			out = append(out, fmt.Sprintf("%d:%d/%s", *pl.NewapiChannelId, c.UsedQuota, mark))
		}
		return strings.Join(out, ",")
	}
	rows := map[int]*newapi.Channel{
		51: {ID: 51, Status: 1, UsedQuota: 7},
		52: {ID: 52, Status: 2, UsedQuota: 8},
	}
	if written, err := CacheStatesFenced(ctx, db, 63, rows, holder); err != nil || written != 2 {
		t.Fatalf("first write on mysql: written=%d err=%v, want 2", written, err)
	}
	if got := cached(); got != "51:7/h,52:8/h" {
		t.Fatalf("cached = %s, want 51:7/h,52:8/h", got)
	}
	if written, err := CacheStatesFenced(ctx, db, 63, rows, holder); err != nil || written != 0 {
		t.Fatalf("replay on mysql: written=%d err=%v, want 0", written, err)
	}
	rows[51] = &newapi.Channel{ID: 51, Status: 1, UsedQuota: 9}
	if written, err := CacheStatesFenced(ctx, db, 63, rows, holder); err != nil || written != 1 {
		t.Fatalf("changed write on mysql: written=%d err=%v, want 1", written, err)
	}
	rows[51] = &newapi.Channel{ID: 51, Status: 1, UsedQuota: 10}
	if written, err := CacheStatesFenced(ctx, db, 63, rows, demoted); !errors.Is(err, syncinfra.ErrLeaseLost) || written != 0 {
		t.Fatalf("a demoted writer's cache batch on mysql: written=%d err=%v, want 0 and ErrLeaseLost", written, err)
	}
	if got := cached(); got != "51:9/h,52:8/h" {
		t.Fatalf("cached = %s after the refused batch, want the rightful writer's content", got)
	}

	snapshots := []SnapshotRow{
		{ChannelID: 500, Snapshot: Snapshot{Status: 1, UsedQuota: 75, Models: "a,b"}},
		{ChannelID: 501, Snapshot: Snapshot{Status: 2, UsedQuota: 8}},
	}
	if err := WriteSnapshotsFenced(ctx, db, snapshots, holder); err != nil {
		t.Fatalf("snapshots on mysql: %v", err)
	}
	// snapshotOf answers a channel's snapshot columns: "status quota models",
	// a dash for one never written.
	snapshotOf := func(id int) string {
		t.Helper()
		var ch models.Channel
		if err := db.First(&ch, "id = ?", id).Error; err != nil {
			t.Fatalf("read channel %d: %v", id, err)
		}
		status, quota := "-", "-"
		if ch.CachedStatus != nil {
			status = strconv.Itoa(*ch.CachedStatus)
		}
		if ch.CachedUsedQuota != nil {
			quota = strconv.FormatFloat(*ch.CachedUsedQuota, 'f', -1, 64)
		}
		return status + " " + quota + " " + ch.ModelsSynced
	}
	if got := snapshotOf(500); got != "1 75 a,b" {
		t.Fatalf("channel 500's snapshot = %q, want status 1, quota 75, models a,b", got)
	}
	// A snapshot without models keeps the column: channel 501 never had any.
	if got := snapshotOf(501); got != "2 8 " {
		t.Fatalf("channel 501's snapshot = %q, want status 2, quota 8, no models", got)
	}
	if err := WriteSnapshotsFenced(ctx, db, []SnapshotRow{{ChannelID: 500, Snapshot: Snapshot{Status: 2, UsedQuota: 1}}}, demoted); !errors.Is(err, syncinfra.ErrLeaseLost) {
		t.Fatalf("a demoted writer's snapshot batch on mysql: err = %v, want ErrLeaseLost", err)
	}
	if got := snapshotOf(500); got != "1 75 a,b" {
		t.Fatalf("channel 500's snapshot = %q after the refused batch, want it untouched", got)
	}
}
