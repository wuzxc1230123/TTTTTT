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
)

// 核对行补登记（BackfillDisabledBillChecks）：applyStatus 先改缓存后登记，
// 中间一次崩溃就留下「缓存禁用、无核对行」的渠道——观察窗过后
// StaleDisabledIDs 压制重读，没有任何自动路径会再发现它，迟到的尾款永远
// 进不了快照列。补登记只填「行完全缺失」的洞：有行的（开着的在盯、关了的
// 走既有 pipeline）不动，窗口外的不动。

var backfillDBRun atomic.Int64

func backfillDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), backfillDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Channel{}, &models.ChannelPlacement{}, &models.BillCheck{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func seedDisabledChannel(t *testing.T, db *gorm.DB, id int, cachedAt int64, pools ...int) {
	t.Helper()
	st, at := 2, cachedAt
	if err := db.Create(&models.Channel{Id: id, OwnerUserId: 7, AdminId: 7,
		Label: "l", Name: fmt.Sprintf("ch%d", id), WantStatus: 1,
		CachedStatus: &st, CachedUpdatedAt: &at}).Error; err != nil {
		t.Fatalf("seed channel %d: %v", id, err)
	}
	for seq, pool := range pools {
		napi := 9000 + id*10 + pool
		if err := db.Create(&models.ChannelPlacement{ChannelId: id, PoolId: int64(pool),
			Seq: seq, State: "created", NewapiChannelId: &napi}).Error; err != nil {
			t.Fatalf("seed placement of %d: %v", id, err)
		}
	}
}

func TestBackfillDisabledBillChecks(t *testing.T) {
	db := backfillDB(t)
	ctx := context.Background()
	now := time.Now().Unix()
	const window = 48 * time.Hour

	// 崩溃洞：窗口内禁用、无核对行（lead 站点 = seq 最低的 7）。
	seedDisabledChannel(t, db, 1, now-3600, 7, 8)
	// 已有开行（正在盯）与关行（正常关单）：一律不动。
	seedDisabledChannel(t, db, 2, now-3600, 7)
	seedDisabledChannel(t, db, 3, now-3600, 7)
	open := models.BillCheck{ChannelId: 2, PoolId: 7, NewApiId: 9027, FirstSeen: now - 600,
		Until: now - 500, DueAt: now - 100, Reason: "disabled", TargetName: "ch2"}
	if err := db.Create(&open).Error; err != nil {
		t.Fatalf("seed open row: %v", err)
	}
	closed := models.BillCheck{ChannelId: 3, PoolId: 7, NewApiId: 9037, FirstSeen: now - 86400,
		Until: now - 86000, DueAt: now - 86000, Done: true, Reason: "disabled", TargetName: "ch3"}
	if err := db.Create(&closed).Error; err != nil {
		t.Fatalf("seed closed row: %v", err)
	}
	// 窗口外的禁用与启用的渠道：不登记。
	seedDisabledChannel(t, db, 4, now-int64(72*time.Hour/time.Second), 7)
	st1, at1 := 1, now-3600
	if err := db.Create(&models.Channel{Id: 5, OwnerUserId: 7, AdminId: 7,
		Label: "l", Name: "ch5", WantStatus: 1, CachedStatus: &st1, CachedUpdatedAt: &at1}).Error; err != nil {
		t.Fatalf("seed enabled channel: %v", err)
	}

	n, err := BackfillDisabledBillChecks(ctx, db, window)
	if err != nil {
		t.Fatalf("backfill: %v", err)
	}
	if n != 1 {
		t.Fatalf("backfilled = %d, want 1 (only the missing row)", n)
	}
	var row models.BillCheck
	if err := db.Where("channel_id = 1").First(&row).Error; err != nil {
		t.Fatalf("the missing row was not registered: %v", err)
	}
	if row.PoolId != 7 || row.NewApiId != 9017 || row.Done || row.Reason != "disabled" || row.TargetName != "ch1" {
		t.Fatalf("registered row = %+v, want pool 7 newapi 9017 open disabled ch1", row)
	}
	var kept models.BillCheck
	if err := db.Where("channel_id = 2").First(&kept).Error; err != nil {
		t.Fatalf("read open row: %v", err)
	}
	if kept.DueAt != open.DueAt || kept.FirstSeen != open.FirstSeen {
		t.Fatalf("an open row was touched: %+v", kept)
	}
	var closedRow models.BillCheck // fresh variable: a reused struct carries its old primary key into First
	if err := db.Where("channel_id = 3").First(&closedRow).Error; err != nil {
		t.Fatalf("read closed row: %v", err)
	}
	if !closedRow.Done {
		t.Fatalf("a closed row was reopened: %+v", closedRow)
	}
	var cnt int64
	if err := db.Model(&models.BillCheck{}).Count(&cnt).Error; err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if cnt != 3 {
		t.Fatalf("%d watch rows, want 3 — channels 4 (out of window) and 5 (enabled) stay unregistered", cnt)
	}

	// 幂等：再跑一遍什么也不补。
	if n, err := BackfillDisabledBillChecks(ctx, db, window); err != nil || n != 0 {
		t.Fatalf("second pass = %d err %v, want 0/nil", n, err)
	}
}

// 缺行超过一页（backfillPage）时逐页翻到底：keyset 按 channel id 前进，
// 登记后的行脱离反连接，翻页自然收敛。
func TestBackfillDisabledBillChecksPagesThrough(t *testing.T) {
	db := backfillDB(t)
	ctx := context.Background()
	now := time.Now().Unix()
	const window = 48 * time.Hour

	const missing = backfillPage + 10
	for i := 1; i <= missing; i++ {
		seedDisabledChannel(t, db, i, now-3600, 7)
	}

	n, err := BackfillDisabledBillChecks(ctx, db, window)
	if err != nil {
		t.Fatalf("backfill: %v", err)
	}
	if n != missing {
		t.Fatalf("backfilled = %d, want %d (two pages)", n, missing)
	}
	var cnt int64
	if err := db.Model(&models.BillCheck{}).Count(&cnt).Error; err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if cnt != missing {
		t.Fatalf("%d watch rows, want %d", cnt, missing)
	}
}
