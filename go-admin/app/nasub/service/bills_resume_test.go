package service

import (
	"context"
	"testing"
	"time"

	"go-admin/app/nasub/models"
)

// 跨账单日的残行清收（resumeStaleRuns）：主轮只认领昨天的账单日（claimRun
// 按账单日查），写者崩溃留在更早账单日的 running/failed 残行之后再没有哪
// 轮来认领——不在这里收，它就永远停在原状态，那天的账单被拖进下一轮的跨
// 度里（钱不丢：水位没动）。

func TestFreezeDailyBillsResumesStaleRunsOfOtherDays(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	day := time.Now().UTC()
	defer func(orig func() time.Time) { dailyNow = orig }(dailyNow)
	dailyNow = func() time.Time { return day }
	seedFamilyUser(t, db, 621, "j", 1)
	seedFamilyProfile(t, db, 621, models.LevelSupplier)
	seedBillBatch(t, db, 1, 621, 0, "a", 10)
	seedBillBatch(t, db, 2, 621, 0, "b", 20)

	// 三天前的残行：跑到游标 1 停住，心跳停在一小时前——主轮对它答 nil。
	oldDay := day.AddDate(0, 0, -3).Format("2006-01-02")
	if err := db.Create(&models.SettleRun{BillDate: oldDay, Status: models.RunRunning, CursorId: 1,
		Scanned: 1, Attempts: 1, StartedAt: day.Unix() - 3600, HeartbeatAt: day.Unix() - 3600}).Error; err != nil {
		t.Fatalf("seed stale ledger: %v", err)
	}

	// 同一轮：残行从游标续跑（批次 2 在旧账单日出账），主日照常出批次 1。
	n, err := FreezeDailyBills(ctx, db)
	if err != nil || n != 2 {
		t.Fatalf("freeze = %d bills err %v, want 2 (resumed old day + today)", n, err)
	}
	if r := latestRun(t, db, oldDay); r.Status != models.RunDone || r.Attempts != 2 ||
		r.CursorId != 2 || r.Created != 1 {
		t.Fatalf("resumed ledger = %+v, want done attempts 2 cursor 2 created 1", r)
	}
	if b := latestBill(t, db, 2); b.BillDate != oldDay || b.QuotaStart != 0 || b.QuotaEnd != 20 {
		t.Fatalf("resumed bill of batch 2 = %+v, want 0→20 on %s", b, oldDay)
	}
	if b := latestBill(t, db, 1); b.BillDate != yesterdayOf(day) || b.QuotaEnd != 10 {
		t.Fatalf("today's bill of batch 1 = %+v, want 0→10 on %s", b, yesterdayOf(day))
	}
	if s := batchOf(t, db, 2); s.BilledQuota != 20 {
		t.Fatalf("watermark of batch 2 = %v, want 20 (moved by the resumed run)", s.BilledQuota)
	}

	// 第二轮：五天前的 failed 残行（同样没人回头）接手；主日台账已完成，
	// 主轮本身无事可做，新的增量全落在清收出的账单上。
	failDay := day.AddDate(0, 0, -5).Format("2006-01-02")
	if err := db.Create(&models.SettleRun{BillDate: failDay, Status: models.RunFailed,
		Error: "boom", Attempts: 1, StartedAt: day.Unix() - 7200,
		HeartbeatAt: day.Unix() - 7200, FinishedAt: day.Unix() - 7000}).Error; err != nil {
		t.Fatalf("seed failed ledger: %v", err)
	}
	seedBillBatch(t, db, 3, 621, 0, "c", 5)
	n, err = FreezeDailyBills(ctx, db)
	if err != nil || n != 1 {
		t.Fatalf("second freeze = %d bills err %v, want 1 (the failed day resumed)", n, err)
	}
	if r := latestRun(t, db, failDay); r.Status != models.RunDone || r.Attempts != 2 || r.Error != "" {
		t.Fatalf("resumed failed ledger = %+v, want done attempts 2 error cleared", r)
	}
	if b := latestBill(t, db, 3); b.BillDate != failDay || b.QuotaEnd != 5 {
		t.Fatalf("resumed bill of batch 3 = %+v, want 0→5 on %s", b, failDay)
	}
}
