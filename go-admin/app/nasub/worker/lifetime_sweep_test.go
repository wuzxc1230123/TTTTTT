package worker

import (
	"context"
	"testing"
	"time"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
)

// 终身兜底 sweep 与 48h 窗口的 sweep 共用一趟（sweepBillChecks），行来源与
// 时间盒各自保留。这里钉住兜底那一半——合并前它没有 worker 级用例：
//   - 3 天没被任何 sweep 盖过戳的关闭行被重读，读数向前折进快照；
//   - 刚被 recent sweep 读过的行（72h 内盖过戳）不归它管——同一轮不读两遍；
//   - 冻结预留之外没有富余时本轮跳过，不去抢当日冻结的预算。
func TestLifetimeSweepReadsOnlyWhatTheRecentSweepLeftBehind(t *testing.T) {
	api := &statAPI{stat: newapi.LogStat{Quota: 777}}
	p := sweepPusher(t, 50, time.Hour,
		&connection.Pool{ID: 83, Name: "p83", QuotaPerUnit: 500000, API: api})
	// 四天前关闭、从没被复核过的一条：窗外，归兜底。
	seedClosedWatch(t, p, 21001, 83, 601, 4*24*3600)
	// 昨天关闭、今早的 recent sweep 刚读过的一条（盖了戳）：不归兜底。
	seedClosedWatch(t, p, 21002, 83, 602, 24*3600)
	if err := p.DB.Model(&models.BillCheck{}).Where("channel_id = ?", 21002).Update("due_at", time.Now().Unix()).Error; err != nil {
		t.Fatal(err)
	}

	p.sweepLifetimeBillChecks(context.Background())
	if api.calls != 1 {
		t.Fatalf("log-stat read %d times, want once — only the row beyond the recent sweeps' reach", api.calls)
	}
	var ch models.Channel
	if err := p.DB.First(&ch, "id = ?", 21001).Error; err != nil {
		t.Fatal(err)
	}
	if ch.CachedUsedQuota == nil || *ch.CachedUsedQuota != 777 {
		t.Fatalf("channel 21001 cached used quota = %v, want 777 folded forward by the lifetime sweep", ch.CachedUsedQuota)
	}
	var row models.BillCheck
	if err := p.DB.First(&row, "channel_id = ?", 21001).Error; err != nil {
		t.Fatal(err)
	}
	if row.DueAt < time.Now().Add(-time.Minute).Unix() {
		t.Fatalf("the swept row's stamp = %d, want now: the next lifetime pass must start behind it", row.DueAt)
	}
}

// 冻结预留之外没有富余（墙根在 freezeReserve + billSweepBudget 之内）：兜底
// 本轮跳过——recent 与当日冻结优先。
func TestLifetimeSweepYieldsWhenTheWallIsClose(t *testing.T) {
	api := &statAPI{stat: newapi.LogStat{Quota: 777}}
	p := sweepPusher(t, 50, time.Hour,
		&connection.Pool{ID: 83, Name: "p83", QuotaPerUnit: 500000, API: api})
	seedClosedWatch(t, p, 21001, 83, 601, 4*24*3600)

	ctx, cancel := context.WithTimeout(context.Background(), freezeReserve+time.Minute)
	defer cancel()
	p.sweepLifetimeBillChecks(ctx)
	if api.calls != 0 {
		t.Fatalf("log-stat read %d times with the freeze's reserve short, want the pass skipped", api.calls)
	}

	// 富余充足（没有 deadline 的上下文）：照常读。
	p.sweepLifetimeBillChecks(context.Background())
	if api.calls != 1 {
		t.Fatalf("log-stat read %d times, want once when the round has room", api.calls)
	}
}
