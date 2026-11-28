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

// SetWantStatus 只把未到达的池标脏:applyStatus 已在现场改掉的池不能再让
// worker 重复下发(站点审计曾显示每次启停两条重复更新)。pending 之外的
// 投放保持干净,want_status 本身仍对全部投放生效。
// -count=N 重跑时共享内存库按名字复用会撞上第一遍的数据：包级序号让每次
// 开库（含重跑）都拿一份全新库。
var setWantDBRun atomic.Int64

func TestSetWantStatusFlagsOnlyPendingPools(t *testing.T) {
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
	}
	for i := range seed {
		if err := db.Create(&seed[i]).Error; err != nil {
			t.Fatalf("seed placement: %v", err)
		}
	}
	if err := db.Create(&models.Channel{Id: 500, WantStatus: 1}).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}

	// 池 7 未到达(fanOut 的 pending),池 8 已在现场生效
	if err := SetWantStatus(context.Background(), db, 500, 2, []int64{7}); err != nil {
		t.Fatalf("SetWantStatus: %v", err)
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
	if len(rows) != 2 {
		t.Fatalf("应有 2 条投放, 得 %d", len(rows))
	}
	if !rows[0].StatusDirty {
		t.Fatalf("pending 池 7 应标记 status_dirty")
	}
	if rows[1].StatusDirty {
		t.Fatalf("已生效的池 8 不应标记 status_dirty(会导致 worker 重复下发)")
	}

	// pending 为空:不再标记任何投放
	if err := SetWantStatus(context.Background(), db, 500, 1, nil); err != nil {
		t.Fatalf("SetWantStatus(empty): %v", err)
	}
	var clean models.ChannelPlacement
	if err := db.Where("channel_id = ? AND pool_id = ?", 500, 8).First(&clean).Error; err != nil {
		t.Fatalf("reload pool 8: %v", err)
	}
	if clean.StatusDirty {
		t.Fatalf("pending 为空时不应标记任何投放")
	}
}
