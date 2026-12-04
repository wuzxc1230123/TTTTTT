package channels

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// 意图先行（CAP 本地消息表顺序）的存储端契约：CommitWantStatus 把
// want_status 与**全部已建投放**的 status_dirty 在同一事务落库（fast path
// 还没跑，谁会送达还不知道，所以全部先标脏）；ClearDirtyPools 是它的对偶
// ——现场送达的池撤旗，未送达的保持 dirty 由 worker 收敛。
// -count=N 重跑时共享内存库按名字复用会撞上第一遍的数据：包级序号让每次
// 开库（含重跑）都拿一份全新库。
var setWantDBRun atomic.Int64

func TestCommitWantStatusMarksAllCreatedDirty(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), setWantDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	seed := []models.ChannelPlacement{
		{ChannelId: 500, PoolId: 7, State: "created"},
		{ChannelId: 500, PoolId: 8, State: "created"},
		{ChannelId: 500, PoolId: 9, State: "failed"},
	}
	for i := range seed {
		if err := db.Create(&seed[i]).Error; err != nil {
			t.Fatalf("seed placement: %v", err)
		}
	}
	if err := db.Create(&models.Channel{Id: 500, WantStatus: 1}).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}

	if err := CommitWantStatus(context.Background(), db, 500, 2); err != nil {
		t.Fatalf("CommitWantStatus: %v", err)
	}
	var ch models.Channel
	if err := db.First(&ch, "id = ?", 500).Error; err != nil {
		t.Fatalf("reload channel: %v", err)
	}
	if ch.WantStatus != 2 {
		t.Fatalf("want_status 应更新为 2, 得 %d", ch.WantStatus)
	}
	var rows []models.ChannelPlacement
	if err := db.Where("channel_id = ?", 500).Order("pool_id").Find(&rows).Error; err != nil {
		t.Fatalf("reload placements: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("应有 3 条投放, 得 %d", len(rows))
	}
	// 已建投放（created）全部标脏——进程此时中断，worker 也会按标志补到位
	if !rows[0].StatusDirty || !rows[1].StatusDirty {
		t.Fatalf("created 投放（池 7/8）都应标记 status_dirty（意图先行）")
	}
	// 非 created（failed）不抢跑：它的状态由 RetryPlacement 管理
	if rows[2].StatusDirty {
		t.Fatalf("failed 投放（池 9）不应被 CommitWantStatus 标脏")
	}
}

func TestClearDirtyPoolsClearsOnlyDelivered(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), setWantDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Channel{}, &models.ChannelPlacement{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	seed := []models.ChannelPlacement{
		{ChannelId: 500, PoolId: 7, State: "created"},
		{ChannelId: 500, PoolId: 8, State: "created", LastError: "站点曾经不可达"},
	}
	for i := range seed {
		if err := db.Create(&seed[i]).Error; err != nil {
			t.Fatalf("seed placement: %v", err)
		}
	}
	if err := db.Create(&models.Channel{Id: 500, WantStatus: 1}).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	if err := CommitWantStatus(context.Background(), db, 500, 2); err != nil {
		t.Fatalf("CommitWantStatus: %v", err)
	}

	// fast path 只送达了池 7：撤它的旗，池 8 保持 dirty 等 worker
	if err := ClearDirtyPools(context.Background(), db, 500, []int64{7}, true, false, false); err != nil {
		t.Fatalf("ClearDirtyPools: %v", err)
	}
	var rows []models.ChannelPlacement
	if err := db.Where("channel_id = ?", 500).Order("pool_id").Find(&rows).Error; err != nil {
		t.Fatalf("reload placements: %v", err)
	}
	if rows[0].StatusDirty {
		t.Fatalf("已送达的池 7 应撤旗（worker 不重复下发）")
	}
	if !rows[1].StatusDirty {
		t.Fatalf("未送达的池 8 应保持 status_dirty")
	}
	if rows[1].LastError == "" {
		t.Fatalf("仍有脏标志的池 8 不应清 last_error（页面与对账要看它）")
	}

	// 池 8 送达后（flags 全清）：last_error 一并清掉
	if err := ClearDirtyPools(context.Background(), db, 500, []int64{8}, true, false, false); err != nil {
		t.Fatalf("ClearDirtyPools(8): %v", err)
	}
	var clean models.ChannelPlacement
	if err := db.Where("channel_id = ? AND pool_id = ?", 500, 8).First(&clean).Error; err != nil {
		t.Fatalf("reload pool 8: %v", err)
	}
	if clean.StatusDirty || clean.LastError != "" {
		t.Fatalf("flags 全清后应连带清 last_error, 得 dirty=%v err=%q", clean.StatusDirty, clean.LastError)
	}

	// delivered 为空是合法调用（全部命中失败/无 live）：不炸不误清
	if err := ClearDirtyPools(context.Background(), db, 500, nil, true, false, false); err != nil {
		t.Fatalf("ClearDirtyPools(empty): %v", err)
	}
}
