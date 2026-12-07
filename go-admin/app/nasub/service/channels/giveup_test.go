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

// GiveUpDirty 停补推：到次后脏标记与 last_error 原样保留（站点上的实际状态
// 与 want_status 仍不一致的事实不能被冲掉），只把 next_attempt_at 停到 park
// 之后；lease 已易主时报 ErrNotFound 且不动行。
// -count=N 重跑时共享内存库按名字复用会撞上第一遍的数据：包级序号让每次
// 开库（含重跑）都拿一份全新库。
var giveupDBRun atomic.Int64

func giveupDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), giveupDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestGiveUpDirtyParksAndKeepsFlags(t *testing.T) {
	db := giveupDB(t)
	lease := time.Now().Unix()
	seed := models.ChannelPlacement{ChannelId: 300, PoolId: 9, State: "created",
		Attempts: pushTestAttempts - 1, NextAttemptAt: lease, StatusDirty: true, LastError: "旧错误"}
	if err := db.Create(&seed).Error; err != nil {
		t.Fatalf("seed placement: %v", err)
	}

	const park = 30 * 24 * time.Hour
	before := time.Now()
	if err := GiveUpDirty(context.Background(), db,
		Job{ChannelID: 300, PoolID: 9, Lease: lease}, park, "站点拒绝"); err != nil {
		t.Fatalf("GiveUpDirty: %v", err)
	}

	var pl models.ChannelPlacement
	if err := db.First(&pl, "channel_id = ? AND pool_id = ?", 300, int64(9)).Error; err != nil {
		t.Fatalf("load placement: %v", err)
	}
	if !pl.StatusDirty {
		t.Fatalf("status_dirty 被清掉了：停推不能冲掉「站点与 want_status 不一致」这个事实")
	}
	if pl.Attempts != pushTestAttempts {
		t.Fatalf("attempts = %d, want %d（本轮尝试必须计入）", pl.Attempts, pushTestAttempts)
	}
	if pl.LastError != "站点拒绝" {
		t.Fatalf("last_error = %q, want 站点拒绝", pl.LastError)
	}
	if !pl.Abandoned {
		t.Fatalf("abandoned 未置位：停泊的投放必须有终态标记，否则派生口径把它当在途，批次状态与快照被永久钉死")
	}
	parked := time.Unix(pl.NextAttemptAt, 0)
	if want := before.Add(park); parked.Before(want.Add(-time.Minute)) || parked.After(want.Add(time.Minute)) {
		t.Fatalf("next_attempt_at = %v, want 停泊在 %v 附近", parked, want)
	}
	if parked.Before(time.Now().Add(time.Hour)) {
		t.Fatalf("停泊时间太近（%v）：到次后必须退出定时重试节奏", parked)
	}
}

func TestGiveUpDirtyLeaseMismatchIsErrNotFound(t *testing.T) {
	db := giveupDB(t)
	lease := time.Now().Unix()
	seed := models.ChannelPlacement{ChannelId: 301, PoolId: 9, State: "created",
		Attempts: 1, NextAttemptAt: lease, StatusDirty: true}
	if err := db.Create(&seed).Error; err != nil {
		t.Fatalf("seed placement: %v", err)
	}

	// 新一轮标脏把 next_attempt_at 顶到了新的租约：旧 lease 的放弃必须作废。
	now := time.Now().Unix()
	if err := db.Model(&models.ChannelPlacement{}).Where("channel_id = ? AND pool_id = ?", 301, int64(9)).
		Update("next_attempt_at", now+3600).Error; err != nil {
		t.Fatalf("re-mark: %v", err)
	}

	err := GiveUpDirty(context.Background(), db,
		Job{ChannelID: 301, PoolID: 9, Lease: lease}, time.Hour, "站点拒绝")
	if err == nil {
		t.Fatalf("旧 lease 的 GiveUpDirty 应报 ErrNotFound，得到 nil")
	}
	var pl models.ChannelPlacement
	if err := db.First(&pl, "channel_id = ? AND pool_id = ?", 301, int64(9)).Error; err != nil {
		t.Fatalf("load placement: %v", err)
	}
	if pl.Attempts != 1 {
		t.Fatalf("attempts = %d, want 1（放弃作废时不得计数）", pl.Attempts)
	}
	if pl.NextAttemptAt != now+3600 {
		t.Fatalf("next_attempt_at = %d, want 新租约 %d", pl.NextAttemptAt, now+3600)
	}
}

// pushTestAttempts 与 worker 的 pushMaxAttempts 同源：store 层测试不 import
// worker 包（会成环），用同一语义的本地常量。
const pushTestAttempts = 10

// TestMarkDirtyClearsAbandoned 锁定放弃→再入队的出口：GiveUpDirty 停泊的
// 渠道，运营重新标脏（重新编辑/启停/换钥）后 abandoned 清零、回到正常补推
// 节奏——这是停泊渠道唯一的自动出口，没有它批次状态就真的卡死。
func TestMarkDirtyClearsAbandoned(t *testing.T) {
	db := giveupDB(t)
	lease := time.Now().Unix()
	seed := models.ChannelPlacement{ChannelId: 302, PoolId: 9, State: "created",
		Attempts: pushTestAttempts, NextAttemptAt: lease, StatusDirty: true, Abandoned: true,
		LastError: "站点拒绝"}
	if err := db.Create(&seed).Error; err != nil {
		t.Fatalf("seed placement: %v", err)
	}

	if err := MarkDirty(context.Background(), db, 302, nil, true, false, false); err != nil {
		t.Fatalf("MarkDirty: %v", err)
	}
	var pl models.ChannelPlacement
	if err := db.First(&pl, "channel_id = ? AND pool_id = ?", 302, int64(9)).Error; err != nil {
		t.Fatalf("load placement: %v", err)
	}
	if pl.Abandoned {
		t.Fatalf("MarkDirty 后 abandoned 仍为 true：人工介入必须撤销放弃、再入队")
	}
	if !pl.StatusDirty {
		t.Fatalf("status_dirty 被清了：MarkDirty 是补推意图，不能反向冲掉事实")
	}
}
