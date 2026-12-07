package service

import (
	"context"
	"math"
	"testing"
	"time"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

// 资金量化与尾差吸收：quantize6 把资金值收口到 DECIMAL(18,6) 的存储网格，
// absorbResidual 把量化残差并进绝对值最大的行——Σ(明细面额) = 账单面额、
// Σ(行应付) = 账单应付在存储值上逐位成立。用例全部避开 0.5ulp 的舍入边界
// （半值落在 float64 表示误差之内，结果依赖二进制表示，不是稳定的断言）。
// 对账链路见 bills_rates_test.go。

func TestQuantize6AndAbsorbResidual(t *testing.T) {
	cases := [...]struct{ in, want float64 }{
		{50, 50},
		{0.0000014, 0.000001},
		{-0.0000016, -0.000002},
		{33.333333333, 33.333333},
		{1e-9, 0},
	}
	for _, c := range cases {
		if got := quantize6(c.in); got != c.want {
			t.Fatalf("quantize6(%v) = %v, want %v", c.in, got, c.want)
		}
	}

	// 残差并进绝对值最大的行：三行各 0.000001 合计 0.000003，总量 0.000002。
	faces := []float64{0.000001, 0.000001, 0.000001}
	absorbResidual(faces, 0.000002)
	if faces[0] != 0 || faces[1] != 0.000001 || faces[2] != 0.000001 {
		t.Fatalf("absorbed faces = %v, want [0 0.000001 0.000001]", faces)
	}
	// 负值行同样适用：残差并进绝对值最大的负行，吸收后仍在网格上。
	neg := []float64{-5, 3, 3}
	absorbResidual(neg, 0.999999)
	if neg[0] != -5.000001 || neg[1] != 3 || neg[2] != 3 {
		t.Fatalf("absorbed negative rows = %v, want [-5.000001 3 3]", neg)
	}
	if s := neg[0] + neg[1] + neg[2]; math.Abs(s-0.999999) > 1e-12 {
		t.Fatalf("absorbed negative sum = %v, want 0.999999", s)
	}
	// 已相等与空集都是无操作。
	same := []float64{2, 3}
	absorbResidual(same, 5)
	if same[0] != 2 || same[1] != 3 {
		t.Fatalf("a matched total moved rows: %v", same)
	}
	absorbResidual(nil, 5)
}

// onGrid 断言一个资金值落在 6 位小数的存储网格上（×10^6 后是整数）。
func onGrid(t *testing.T, v float64) {
	t.Helper()
	if d := math.Abs(v*1e6 - math.Round(v*1e6)); d > 1e-6 {
		t.Fatalf("value %v is off the 6dp grid (drift %v)", v, d)
	}
}

// 冻结链路的尾差吸收：三条渠道读数 0.500001/0.250001/0.250001（单位
// 0.333333）——账单面额 0.333334，明细行各自量化为 0.166667/0.083334/
// 0.083334（合计 0.333335）：残差 -0.000001 并进绝对值最大的首行后，明细
// 面额合计回到账单面额，行应付（面价 1）合计回到账单应付。
func TestFreezeDailyBillsDetailsTailAbsorption(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	day := time.Now().UTC()
	defer func(orig func() time.Time) { dailyNow = orig }(dailyNow)
	dailyNow = func() time.Time { return day }
	old := homeUnitOverride
	homeUnitOverride = 0.333333
	t.Cleanup(func() { homeUnitOverride = old })
	seedFamilyUser(t, db, 651, "d", 1)
	seedFamilyProfile(t, db, 651, models.LevelSupplier)
	g := templateGroupID(t, db, seedBillTemplate(t, db, "tpl-tail", 1, 1))
	seedBillBatch(t, db, 1, 651, g, "tail", 0.500001, 0.250001, 0.250001)

	if n, err := FreezeDailyBills(ctx, db); err != nil || n != 1 {
		t.Fatalf("freeze = %d bills err %v, want 1/nil", n, err)
	}
	b := latestBill(t, db, 1)
	if math.Abs(b.FaceUsd-0.333334) > 1e-12 || math.Abs(b.PayableUsd-0.333334) > 1e-12 {
		t.Fatalf("bill = face %v payable %v, want 0.333334/0.333334", b.FaceUsd, b.PayableUsd)
	}
	var rows []models.SettleBillChannel
	if err := db.Model(&models.SettleBillChannel{}).Where("bill_id = ?", b.Id).
		Order("face_usd DESC, channel_id").Find(&rows).Error; err != nil {
		t.Fatalf("read details: %v", err)
	}
	if len(rows) != 3 || rows[0].FaceUsd != 0.166666 || rows[1].FaceUsd != 0.083334 || rows[2].FaceUsd != 0.083334 {
		t.Fatalf("detail faces = %v, want [0.166666 0.083334 0.083334] (residual on the largest row)", rows)
	}
	sum := 0.0
	for _, r := range rows {
		onGrid(t, r.FaceUsd)
		sum += r.FaceUsd
	}
	if math.Abs(sum-b.FaceUsd) > 1e-12 {
		t.Fatalf("detail faces sum %v, bill face %v — the residual must absorb", sum, b.FaceUsd)
	}

	// 读侧行应付的合计同样回到账单应付（该批次面价 1，行应付 = 行面额）。
	e := &Suppliers{}
	e.Orm = db
	caller := channels.Caller{UserID: 1, Username: "admin", AllData: true}
	var out []dto.SettleBillChannelRow
	if err := e.SettleBillChannels(ctx, caller, 651, int(b.Id), &out); err != nil {
		t.Fatalf("read bill channels: %v", err)
	}
	paySum := 0.0
	for _, r := range out {
		onGrid(t, r.PayableUsd)
		paySum += r.PayableUsd
	}
	if math.Abs(paySum-b.PayableUsd) > 1e-12 {
		t.Fatalf("row payables sum %v, bill payable %v", paySum, b.PayableUsd)
	}
}

// 行应付吸尾差（读侧）：折扣让各行应付各自量化后与账单应付差出残差——
// 并进面额最大的行后合计逐位相等（面额 5+5、折扣 0.3333335）。
func TestSettleBillChannelsPayableTail(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	seedFamilyUser(t, db, 661, "d", 1)
	seedFamilyProfile(t, db, 661, models.LevelSupplier)
	b := models.SettleBill{OwnerUserId: 661, SupplyId: 1, SupplyLabel: "t", BillDate: "2026-01-01",
		FaceUsd: 10, Rate: 0.3333335, PayableUsd: quantize6(10 * 0.3333335), Status: models.BillUnsettled}
	if err := db.Create(&b).Error; err != nil {
		t.Fatalf("seed bill: %v", err)
	}
	for i, f := range []float64{5, 5} {
		if err := db.Create(&models.SettleBillChannel{BillId: b.Id, ChannelId: 500 + i, FaceUsd: f}).Error; err != nil {
			t.Fatalf("seed detail: %v", err)
		}
	}
	e := &Suppliers{}
	e.Orm = db
	caller := channels.Caller{UserID: 1, Username: "admin", AllData: true}
	var out []dto.SettleBillChannelRow
	if err := e.SettleBillChannels(ctx, caller, 661, int(b.Id), &out); err != nil {
		t.Fatalf("read rows: %v", err)
	}
	sum := 0.0
	for _, r := range out {
		onGrid(t, r.PayableUsd)
		sum += r.PayableUsd
	}
	if len(out) != 2 || math.Abs(sum-b.PayableUsd) > 1e-12 {
		t.Fatalf("row payables sum %v over %d rows, bill payable %v", sum, len(out), b.PayableUsd)
	}
}

// 漂移对账：合并读数跌破水位的批次与其缺口被量出来（软删渠道的读数照常计
// 入，与冻结聚合同口径）；在途批次与无渠道批次不计；单位换算进美元。
func TestBillDrift(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	seedFamilyUser(t, db, 671, "d", 1)
	seedFamilyProfile(t, db, 671, models.LevelSupplier)
	a, chA := seedBillBatch(t, db, 1, 671, 0, "reset", 40) // 水位 100：缺口 53
	seedBillBatch(t, db, 2, 671, 0, "growing", 50)         // 水位 20：在途，不计
	seedBillBatch(t, db, 3, 671, 0, "no-channels")         // 无渠道：不计
	del := 7.0                                             // 软删渠道的读数照常计入缺口
	if err := db.Create(&models.Channel{Id: 60001, OwnerUserId: 671, AdminId: a.AdminId,
		SupplyId: &a.Id, CachedUsedQuota: &del}).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	if err := channels.SoftDeleteChannel(ctx, db, 60001, 1); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	if err := db.Model(&models.Supply{}).Where("id = ?", a.Id).Update("billed_quota", 100).Error; err != nil {
		t.Fatalf("set watermark: %v", err)
	}

	batches, quota, usd, err := BillDrift(ctx, db)
	if err != nil {
		t.Fatalf("drift: %v", err)
	}
	// 缺口 = 100 − (40 + 7) = 53 quota = $26.5（单位 0.5）。
	if batches != 1 || math.Abs(quota-53) > 1e-9 || math.Abs(usd-26.5) > 1e-9 {
		t.Fatalf("drift = %d batches %.6f quota $%.4f, want 1/53/26.5", batches, quota, usd)
	}

	// 读数涨回水位以上：漂移归零。
	setChannelQuota(t, db, chA[0], 200)
	batches, quota, _, err = BillDrift(ctx, db)
	if err != nil || batches != 0 || quota != 0 {
		t.Fatalf("drift after recovery = %d/%v err %v, want 0/0/nil", batches, quota, err)
	}
}
