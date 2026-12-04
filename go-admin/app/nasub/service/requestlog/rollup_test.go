package requestlog

import (
	"context"
	"testing"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// The rollup and the retention, on an in-memory database: a round rewrites an
// hour whole (so the sync's re-read overlaps never count twice), the current
// hour is refreshed but not marked, and what fell past the retention goes.

func hourRow(t *testing.T, db *gorm.DB, supply, hour, channel int64) (models.RequestLogHour, bool) {
	t.Helper()
	var rows []models.RequestLogHour
	if err := db.Where("supply_id = ? AND hour = ? AND channel_id = ?", supply, hour, channel).Limit(1).Find(&rows).Error; err != nil {
		t.Fatalf("read the hour %d/%d/%d: %v", supply, hour, channel, err)
	}
	if len(rows) == 0 {
		return models.RequestLogHour{}, false
	}
	return rows[0], true
}

func sumHourQuota(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&models.RequestLogHour{}).Select("COALESCE(SUM(quota), 0)").Scan(&n).Error; err != nil {
		t.Fatalf("sum the rollup: %v", err)
	}
	return n
}

func TestRollupRoundRewritesHoursAndResumes(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	H := int64(hourBase)
	// 站点 7 有一行游标（同步写过它）；站点 8 没有：本轮只管有游标的站点。
	if err := db.Create(&models.RequestLogCursor{PoolId: 7}).Error; err != nil {
		t.Fatalf("seed cursor: %v", err)
	}
	seedLog(t, db, 7, H+10, 1, 3, 10001, 9, "a", 100)
	seedLog(t, db, 7, H+20, 2, 3, 10001, 9, "a", 0)    // 缓存命中：一次请求，不要钱
	seedLog(t, db, 7, H+3610, 3, 3, 10001, 9, "a", 50) // 当前小时
	seedLog(t, db, 7, H+3620, 4, 3, 10002, 9, "a", 5)  // 当前小时、另一个渠道
	seedLog(t, db, 8, H+15, 1, 3, 10001, 9, "a", 7)    // 没有游标的站点

	if err := RollupRound(ctx, db, H+3630, testKeep); err != nil {
		t.Fatalf("rollup round: %v", err)
	}
	// 从未标记过的站点从它最旧的明细所在的小时起，汇总到当前小时并标记。
	sealed, ok := hourRow(t, db, 3, H, 10001)
	if !ok || sealed.Requests != 2 || sealed.Quota != 100 || sealed.UseTimeSum != 4 ||
		sealed.UseTimeMax != 2 || sealed.FirstAt != H+10 || sealed.LastAt != H+20 || sealed.OwnerUserId != 9 {
		t.Fatalf("sealed hour = %+v (found %v)", sealed, ok)
	}
	cur, ok := hourRow(t, db, 3, H+3600, 10001)
	if !ok || cur.Requests != 1 || cur.Quota != 50 {
		t.Fatalf("current hour = %+v (found %v)", cur, ok)
	}
	if other, ok := hourRow(t, db, 3, H+3600, 10002); !ok || other.Requests != 1 || other.Quota != 5 {
		t.Fatalf("current hour, other channel = %+v (found %v)", other, ok)
	}
	if got := sumHourQuota(t, db); got != 155 {
		t.Fatalf("rollup sums to %d, want 155: the pool without a cursor must stay out", got)
	}
	if c := cursorOf(t, db, 7); c.RolledUntil != H+3600 {
		t.Fatalf("rolled_until = %d, want the current hour %d", c.RolledUntil, H+3600)
	}

	// 当前小时又进了一行：整小时重写（是 3 行，不是「2 + 3」），封存过的小时不再动，
	// 当前小时仍不标记。
	seedLog(t, db, 7, H+3640, 5, 3, 10001, 9, "a", 1)
	if err := RollupRound(ctx, db, H+3700, testKeep); err != nil {
		t.Fatalf("second round: %v", err)
	}
	if cur, _ := hourRow(t, db, 3, H+3600, 10001); cur.Requests != 2 || cur.Quota != 51 || cur.LastAt != H+3640 {
		t.Fatalf("current hour after a new row = %+v", cur)
	}
	if sealed, _ := hourRow(t, db, 3, H, 10001); sealed.Requests != 2 || sealed.Quota != 100 {
		t.Fatalf("the sealed hour was touched: %+v", sealed)
	}
	if c := cursorOf(t, db, 7); c.RolledUntil != H+3600 || c.CursorAt != 0 {
		t.Fatalf("after a same-hour round: %+v", c)
	}

	// 进到下一个小时：上一个小时封存并标记，当前小时还没有行。
	if err := RollupRound(ctx, db, H+7200+5, testKeep); err != nil {
		t.Fatalf("third round: %v", err)
	}
	if c := cursorOf(t, db, 7); c.RolledUntil != H+7200 {
		t.Fatalf("rolled_until = %d, want %d", c.RolledUntil, H+7200)
	}
	if cur, _ := hourRow(t, db, 3, H+3600, 10001); cur.Requests != 2 || cur.Quota != 51 {
		t.Fatalf("the freshly sealed hour = %+v", cur)
	}
	if got := sumHourQuota(t, db); got != 156 {
		t.Fatalf("rollup sums to %d, want 156", got)
	}
}

func TestRollupCatchUpStopsAtTheRetention(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	H := int64(hourBase)
	now := H + 40*day
	// 一个从未标记、一个标记停在 40 天前：都不该从 40 天前起一小时一小时地补——
	// 保留期之外的明细已在（或即将在）清除之列，汇进来只会多出删不掉的汇总行。
	for _, id := range []int64{7, 8} {
		if err := db.Create(&models.RequestLogCursor{PoolId: id}).Error; err != nil {
			t.Fatalf("seed cursor %d: %v", id, err)
		}
		seedLog(t, db, id, H, 1, 3, 10001, 9, "a", 1)         // 保留期外
		seedLog(t, db, id, now-3*day, 2, 3, 10001, 9, "a", 2) // 保留期内
	}
	if err := db.Exec("UPDATE nasub_request_log_cursor SET rolled_until = ? WHERE pool_id = 8", H).Error; err != nil {
		t.Fatalf("mark pool 8: %v", err)
	}
	if err := RollupRound(ctx, db, now, testKeep); err != nil {
		t.Fatalf("rollup round: %v", err)
	}
	cur := now - now%hourSec
	want := cur - 3*day
	var rows []models.RequestLogHour
	if err := db.Find(&rows).Error; err != nil {
		t.Fatalf("read the rollup: %v", err)
	}
	// 汇总键是（批次, 小时, 渠道），不含站点：两个站点的行并成一行。
	if len(rows) != 1 || rows[0].Hour != want || rows[0].Quota != 2 {
		t.Fatalf("rollup = %+v, want one row of the hour %d summing 2 (the row past the retention stays out)", rows, want)
	}
	for _, id := range []int64{7, 8} {
		if c := cursorOf(t, db, id); c.RolledUntil != cur {
			t.Fatalf("pool %d rolled_until = %d, want %d", id, c.RolledUntil, cur)
		}
	}
}

func TestMaintainDropsExpiredRowsWithoutPartitions(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	const now = 1_800_000_045
	firstDay := models.RequestLogDayStart(now - testKeepSec)
	seedLog(t, db, 7, firstDay-10, 1, 3, 10001, 9, "a", 1)
	seedLog(t, db, 7, firstDay-day, 2, 3, 10001, 9, "a", 1)
	seedLog(t, db, 8, firstDay-1, 1, 3, 10001, 9, "a", 1) // 另一个站点的同一个 log_id
	seedLog(t, db, 7, firstDay, 3, 3, 10001, 9, "a", 1)   // 边界：保留
	seedHour(t, db, 3, firstDay-hourSec, 10001, 9, 5, 5)  // 主表不该再汇总明细已经没了的那一天
	seedHour(t, db, 3, firstDay, 10001, 9, 5, 5)

	rep, err := Maintain(ctx, db, testKeep, now)
	if err != nil {
		t.Fatalf("maintain: %v", err)
	}
	if rep.PartitionsAdded != 0 || rep.PartitionsDropped != 0 || rep.RowsDeleted != 3 || rep.HourRowsDeleted != 1 {
		t.Fatalf("report = %+v, want 3 detail rows and 1 rollup row deleted by the fallback", rep)
	}
	var n int64
	db.Model(&models.RequestLog{}).Count(&n)
	var kept []models.RequestLog
	db.Find(&kept)
	if n != 1 || len(kept) != 1 || kept[0].PoolId != 7 || kept[0].LogId != 3 || kept[0].CreatedAt != firstDay {
		t.Fatalf("detail left = %+v, want the row on the boundary", kept)
	}
	db.Model(&models.RequestLogHour{}).Count(&n)
	if n != 1 {
		t.Fatalf("rollup rows left = %d, want the one on the boundary", n)
	}

	// 再跑一轮：没有可删的，也不报错。
	rep, err = Maintain(ctx, db, testKeep, now+600)
	if err != nil || rep.RowsDeleted != 0 || rep.HourRowsDeleted != 0 {
		t.Fatalf("second round = %+v err=%v, want nothing to do", rep, err)
	}
}

func TestMaintainDeletesPastOneBatch(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	now := int64(hourBase) + 100
	firstDay := models.RequestLogDayStart(now - testKeepSec)
	// 比一轮的一个批次多：剩下的下一批接着删，而不是留在那儿等明天。
	rows := make([]models.RequestLog, 0, deleteBatch+505)
	for i := range deleteBatch + 505 {
		rows = append(rows, models.RequestLog{PoolId: 7, CreatedAt: firstDay - 1 - int64(i%3600), LogId: int64(i + 1),
			SupplyId: 3, ChannelId: 10001, OwnerUserId: 9, Type: models.RequestLogConsume, ModelName: "a"})
	}
	if err := db.CreateInBatches(&rows, 500).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	rep, err := Maintain(ctx, db, testKeep, now)
	if err != nil || rep.RowsDeleted != int64(len(rows)) {
		t.Fatalf("maintain = %+v err=%v, want all %d expired rows deleted", rep, err, len(rows))
	}
	if n, _ := countRows(t, db); n != 0 {
		t.Fatalf("%d expired rows left", n)
	}
}
