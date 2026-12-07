package channels

import (
	"context"
	"testing"
	"time"

	"go-admin/app/nasub/models"
)

// LifetimeBillChecks：终身兜底的行来源——3 天没被任何 sweep 盖戳的关闭行，
// 最久未复核优先；新盖过戳的（48h 窗内的 daily sweep 刚碰过）不进。
func TestLifetimeBillChecks(t *testing.T) {
	db := backfillDB(t)
	ctx := context.Background()
	now := time.Now().Unix()
	rows := []models.BillCheck{
		{ChannelId: 1, Done: true, DueAt: now - 96*3600}, // 4 天没碰：入选
		{ChannelId: 2, Done: true, DueAt: now - 80*3600}, // 3.3 天：入选（比 1 的戳新，排后）
		{ChannelId: 3, Done: true, DueAt: now - 24*3600}, // 1 天前被 daily sweep 盖过：不进
		{ChannelId: 4, Done: false, DueAt: now - 96*3600}, // 未关闭：不进
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatalf("seed bill check %d: %v", rows[i].ChannelId, err)
		}
	}

	got := LifetimeBillChecks(ctx, db, now-72*3600, 10)
	if len(got) != 2 || got[0].ChannelId != 1 || got[1].ChannelId != 2 {
		t.Fatalf("lifetime rows = %v, want channels [1 2] oldest-sweep-first", got)
	}

	// 分页：limit 1 先给最久未复核的 channel 1，盖戳后轮到 channel 2。
	got = LifetimeBillChecks(ctx, db, now-72*3600, 1)
	if len(got) != 1 || got[0].ChannelId != 1 {
		t.Fatalf("paged rows = %v, want channel 1 first", got)
	}
	if err := db.Model(&models.BillCheck{}).Where("channel_id = ?", 1).Update("due_at", now).Error; err != nil {
		t.Fatalf("stamp swept: %v", err)
	}
	got = LifetimeBillChecks(ctx, db, now-72*3600, 10)
	if len(got) != 1 || got[0].ChannelId != 2 {
		t.Fatalf("after stamping, rows = %v, want channel 2 only", got)
	}
}
