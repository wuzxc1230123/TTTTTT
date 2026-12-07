package channels

import (
	"context"
	"testing"

	"go-admin/app/nasub/models"
)

// 快照写的两条护栏：只向前（低读数不得打回高金额读数——NULL 视作 0，站点宕
// 机/轻量读只覆盖部分投放时的短暂低合计因此无害；真正的站点重置本就落在
// 「回落不记账」语义内），与 KeepQuota（换算系数未知保留列值，落一个未换算
// 的裸值进主站点口径列是谎言且会被只向前钉住）。
func TestWriteSnapshotsOnlyForward(t *testing.T) {
	db := syncSupplyDB(t)
	ctx := context.Background()
	seedSyncSupply(t, db, 91, 1)
	seedSyncChannel(t, db, 610, 91, 1, nil) // 从未读过：NULL
	seedSyncChannel(t, db, 611, 91, 1, nil)
	seedSyncChannel(t, db, 612, 91, 1, nil)
	quotaOf := func(t *testing.T, id int) float64 {
		t.Helper()
		var row models.Channel
		if err := db.First(&row, "id = ?", id).Error; err != nil {
			t.Fatalf("reload channel %d: %v", id, err)
		}
		if row.CachedUsedQuota == nil {
			return 0
		}
		return *row.CachedUsedQuota
	}

	// 首写：NULL 落值正常；三条各落 100 / 100 / 50。
	if err := WriteSnapshots(ctx, db, []SnapshotRow{
		{ChannelID: 610, Snapshot: Snapshot{UsedQuota: 100}},
		{ChannelID: 611, Snapshot: Snapshot{Status: 1, UsedQuota: 100}},
		{ChannelID: 612, Snapshot: Snapshot{Status: 1, UsedQuota: 50}},
	}); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if got := quotaOf(t, 610); got != 100 {
		t.Fatalf("NULL 起点落 100, 得 %v", got)
	}

	// 低读数打不回高读数；更高读数正常覆盖；KeepQuota 原样保留。
	if err := WriteSnapshots(ctx, db, []SnapshotRow{
		{ChannelID: 610, Snapshot: Snapshot{UsedQuota: 50}},
		{ChannelID: 611, Snapshot: Snapshot{UsedQuota: 200}},
		{ChannelID: 612, Snapshot: Snapshot{Status: 2, KeepQuota: true}},
	}); err != nil {
		t.Fatalf("second write: %v", err)
	}
	if got := quotaOf(t, 610); got != 100 {
		t.Fatalf("低读数不得打回存量, 得 %v", got)
	}
	if got := quotaOf(t, 611); got != 200 {
		t.Fatalf("更高读数应覆盖, 得 %v", got)
	}
	if got := quotaOf(t, 612); got != 50 {
		t.Fatalf("KeepQuota 保留列值, 得 %v", got)
	}
}

// PlacementClaimAlive：补偿删除的 CAS 复核——认领时锁下的 next_attempt_at
// 原样还在才算活着；被第二个认领翻走（租约过期接管）、行消失都答 false。
func TestPlacementClaimAlive(t *testing.T) {
	db := syncSupplyDB(t)
	seedSyncSupply(t, db, 92, 1)
	seedSyncChannel(t, db, 620, 92, 1, nil)
	pl := models.ChannelPlacement{ChannelId: 620, PoolId: 7, State: "pushing", NextAttemptAt: 1700}
	if err := db.Create(&pl).Error; err != nil {
		t.Fatalf("seed placement: %v", err)
	}

	if alive, err := PlacementClaimAlive(context.Background(), db, 620, 7, 1700); err != nil || !alive {
		t.Fatalf("同租约应答活着, alive=%v err=%v", alive, err)
	}
	// 第二个认领接管：next_attempt_at 翻成新租约。
	if err := db.Model(&models.ChannelPlacement{}).Where("channel_id = ?", 620).
		Update("next_attempt_at", 1900).Error; err != nil {
		t.Fatalf("take over: %v", err)
	}
	if alive, err := PlacementClaimAlive(context.Background(), db, 620, 7, 1700); err != nil || alive {
		t.Fatalf("被接管的旧租约应答失活, alive=%v err=%v", alive, err)
	}
	// 行软删：同样答 false（无处复核 = 不删）。
	if err := db.Delete(&models.ChannelPlacement{}, "channel_id = ?", 620).Error; err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	if alive, err := PlacementClaimAlive(context.Background(), db, 620, 7, 1900); err != nil || alive {
		t.Fatalf("行已删应答失活, alive=%v err=%v", alive, err)
	}
}
