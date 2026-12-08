package channels

import (
	"context"
	"encoding/json"
	"testing"

	"go-admin/app/nasub/models"
)

// DemoteGoneStatuses：远端归属全部落空的「幽灵启用」快照降为停用，批次状态
// 派生随之自动翻停——mock-loss 一类「本地在册、远端已删/创建失败」场景的
// 自动收口（第一半是快照降级，第二半是 rollup 守卫不再把 failed 当在途）。
func TestDemoteGoneStatusesAndBatchFlip(t *testing.T) {
	db := syncSupplyDB(t)
	ctx := context.Background()
	// 批次 9：两条幽灵（站点已删的 created + 创建失败的 failed），全部降级后
	// 批次应自动翻停；批次 10：真在册/未读/无投放行的渠道，快照不得被误伤。
	seedSyncSupply(t, db, 9, 1)
	seedSyncSupply(t, db, 10, 1)
	seedSyncChannel(t, db, 51, 9, 1, intPtr(1)) // created + 读过 + 行没了 = gone
	seedSyncChannel(t, db, 52, 9, 1, intPtr(1)) // failed：创建失败（终态）
	seedSyncChannel(t, db, 53, 10, 1, intPtr(1)) // created 且有缓存行 = 真在册
	seedSyncChannel(t, db, 54, 10, 1, intPtr(1)) // created 未读（state_at=0）：在途
	seedSyncChannel(t, db, 55, 10, 1, nil) // 无投放行的老渠道：不判（快照保持未探测）
	placements := []models.ChannelPlacement{
		{ChannelId: 51, PoolId: 7, State: "created", StateAt: 1000},
		{ChannelId: 52, PoolId: 7, State: "failed", Attempts: 2},
		{ChannelId: 53, PoolId: 7, State: "created", StateAt: 1000, StateJson: json.RawMessage(`{"id":53,"status":1}`)},
		{ChannelId: 54, PoolId: 7, State: "created"},
	}
	for i := range placements {
		if err := db.Create(&placements[i]).Error; err != nil {
			t.Fatalf("seed placement %d: %v", placements[i].ChannelId, err)
		}
	}

	DemoteGoneStatuses(ctx, db, nil)

	cached := func(id int) *int {
		var row models.Channel
		if err := db.First(&row, "id = ?", id).Error; err != nil {
			t.Fatalf("reload channel %d: %v", id, err)
		}
		return row.CachedStatus
	}
	if got := cached(51); got == nil || *got != 2 {
		t.Fatalf("远端已删渠道 51 的幽灵启用应降为 2, 得 %v", got)
	}
	if got := cached(52); got == nil || *got != 2 {
		t.Fatalf("创建失败渠道 52 的幽灵启用应降为 2, 得 %v", got)
	}
	if got := cached(53); got == nil || *got != 1 {
		t.Fatalf("真在册渠道 53 不得被降级, 得 %v", got)
	}
	if got := cached(54); got == nil || *got != 1 {
		t.Fatalf("未读投放渠道 54（在途）不得被降级, 得 %v", got)
	}
	if got := cached(55); got != nil {
		t.Fatalf("无投放行的老渠道 55 不判, 得 %v", *got)
	}

	// 批次状态兜底轮：先降快照再派生——批次 9 全关（守卫不再被 failed 挡住）
	// 翻成 2；批次 10 有一条真启用保持 1。
	DemoteGoneStatuses(ctx, db, nil) // 幂等：再跑一遍同值 no-op
	SyncAllSupplyStatuses(ctx, db)
	if got := supplyStatus(t, db, 9); got != 2 {
		t.Fatalf("远端归属全部落空的批次应自动翻成停用, 得 %d", got)
	}
	if got := supplyStatus(t, db, 10); got != 1 {
		t.Fatalf("有真启用的批次应保持 1, 得 %d", got)
	}
	if n := auditCount(t, db, "supply.auto_status"); n != 1 {
		t.Fatalf("只有批次 9 真实翻转, 应 1 条审计, 得 %d", n)
	}

	// 渠道事后真被重建（重推成功读回启用）→ 批次自愈翻回 1
	if err := db.Model(&models.ChannelPlacement{}).Where("channel_id = 51").
		Updates(map[string]any{"state": "created", "state_at": 2000,
			"state_json": json.RawMessage(`{"id":51,"status":1}`)}).Error; err != nil {
		t.Fatalf("stage rebuild: %v", err)
	}
	if err := db.Model(&models.Channel{}).Where("id = 51").Update("cached_status", 1).Error; err != nil {
		t.Fatalf("stage read-back: %v", err)
	}
	SyncAllSupplyStatuses(ctx, db)
	if got := supplyStatus(t, db, 9); got != 1 {
		t.Fatalf("重建成功后批次应自愈翻回 1, 得 %d", got)
	}
}

// 1807600 之前就有的投放行，库里 abandoned 是 NULL 而不是 0（裸补列不留
// 缺省值；1807700 才把存量归零）。它带着未落地的改动时照样承载渠道：快照
// 不被误降级，批次的「投递在途」守卫照样生效——两处判据都把 NULL 读作
// 「未放弃」。
func TestARowFromBeforeTheAbandonedColumnStillCarriesItsChannel(t *testing.T) {
	db := syncSupplyDB(t)
	ctx := context.Background()
	seedSyncSupply(t, db, 11, 1)
	seedSyncChannel(t, db, 61, 11, 1, intPtr(1)) // 启用中：站点行已读空，状态改动还在途
	seedSyncSupply(t, db, 12, 1)
	seedSyncChannel(t, db, 62, 12, 1, intPtr(2)) // 人工启用在途：快照还是旧的「关」
	placements := []models.ChannelPlacement{
		{ChannelId: 61, PoolId: 7, State: "created", StateAt: 1000, StatusDirty: true},
		{ChannelId: 62, PoolId: 7, State: "created", StateAt: 1000, StatusDirty: true},
	}
	for i := range placements {
		if err := db.Create(&placements[i]).Error; err != nil {
			t.Fatalf("seed placement %d: %v", placements[i].ChannelId, err)
		}
	}
	if err := db.Exec("UPDATE nasub_channel_placement SET abandoned = NULL").Error; err != nil {
		t.Fatalf("age the rows to before 1807600: %v", err)
	}

	DemoteGoneStatuses(ctx, db, nil)
	SyncAllSupplyStatuses(ctx, db)

	var row models.Channel
	if err := db.First(&row, "id = ?", 61).Error; err != nil {
		t.Fatalf("reload channel 61: %v", err)
	}
	if row.CachedStatus == nil || *row.CachedStatus != 1 {
		t.Fatalf("渠道 61 的改动还在途，快照被降成 %v", row.CachedStatus)
	}
	if got := supplyStatus(t, db, 11); got != 1 {
		t.Fatalf("批次 11 的渠道仍在启用，状态 = %d", got)
	}
	if got := supplyStatus(t, db, 12); got != 1 {
		t.Fatalf("批次 12 的人工启用在途，不得被自动翻停，得 %d", got)
	}
	if n := auditCount(t, db, "supply.auto_status"); n != 0 {
		t.Fatalf("两个批次都不该翻转，却写了 %d 条审计", n)
	}
}
