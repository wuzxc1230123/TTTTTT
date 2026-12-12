package service

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	commonmodels "go-admin/common/models"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/syncinfra"
)

// 本文件补结算舰队的补偿与围栏细节（主路径见 settlements_test.go /
// settlements_audit_test.go）：
//  1. 闸门查询出错 = 按未就绪处理：宁可晚出账，不可缺数据出账；
//  2. writeBill 的租约栅栏：丢了租约的旧持有者写不进账单（FOR UPDATE 锁
//     租约行与接管串行化）；
//  3. settleDay 逐供应商写账：一家的账单被冻结（已结算）不拦其他家——
//     失败家由下一轮窗口补上；
//  4. 窗外对账读数清场：backfill 窗外全删、recompute 窗外的 ok/diff 删、
//     deferred 在补账窗内豁免。

// 闸门查询出错（站点表读不了）必须按「未就绪」处理：整窗让路、不落任何
// 账单、也不落让路读数（读数依赖滞后站点清单，查询失败时无从谈起）——
// 宁可晚出，不可缺数据出账。
func TestSettlementGateDefersOnQueryError(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	_, day9 := billDay(t, "2026-12-08")
	s.nowf = func() int64 { return day9 + 12*3600 }

	// 弄坏闸门的查询源：laggingSites ok=false → 每一天都让路
	if err := db.Migrator().DropTable("nasub_site"); err != nil {
		t.Fatalf("drop site table: %v", err)
	}
	if n := s.Round(context.Background()); n != 0 {
		t.Fatalf("round with broken gate query wrote %d bills, want 0", n)
	}
	var bills int64
	db.Model(&models.SettlementBill{}).Count(&bills)
	if bills != 0 {
		t.Fatalf("bills = %d, want 0（查询失败不出账）", bills)
	}
	var readings int64
	db.Model(&models.SettlementReconcile{}).Count(&readings)
	if readings != 0 {
		t.Fatalf("reconcile rows = %d, want 0（查询失败无可落痕的滞后清单）", readings)
	}
	// 恢复后照常出账（补偿=下一轮窗口重试）
	if err := db.AutoMigrate(&models.Site{}); err != nil {
		t.Fatalf("restore site table: %v", err)
	}
	if err := db.Create(&models.Site{Model: commonmodels.Model{Id: 1}, Name: "site1",
		BaseUrl: "https://s1.example.com", Platform: "newapi_token", Enabled: true, QuotaPerUnit: 500000}).Error; err != nil {
		t.Fatalf("reseed site: %v", err)
	}
	if n, err := s.RunDaily(context.Background(), "2026-12-08", "测试", false); err != nil || n != 3 {
		t.Fatalf("run daily after restore: n=%d err=%v, want 3（恢复后补出）", n, err)
	}
}

// writeBill 的租约栅栏：租约被别的实例接管后，旧持有者的写账事务必须整
// 体回滚——FOR UPDATE 锁租约行把提交与接管串行化，长计算跑过 TTL 的轮
// 不得越过新持有者落账。
func TestSettlementWriteBillFencedByWorkerLease(t *testing.T) {
	db := settlementsDB(t)
	if err := db.AutoMigrate(&syncinfra.WorkerLease{}); err != nil {
		t.Fatalf("migrate lease: %v", err)
	}
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	_, day9 := billDay(t, "2026-12-08")
	now := day9 + 3601 // 12-09 01:00:01 → 可出 12-08
	s.nowf = func() int64 { return now }
	l := syncinfra.NewLease(db, "t:settle", syncinfra.LeaseSlotSettle)
	s.lease = l
	ctx := context.Background()

	// 持有租约后被第三方接管（接管语义：过期 + 换主）：settleDay 全部写账
	// 被栅栏拦下
	if !l.Acquire(day9) {
		t.Fatal("acquire = false")
	}
	if err := db.Model(&syncinfra.WorkerLease{}).Where("id = ?", syncinfra.LeaseSlotSettle).
		Updates(map[string]interface{}{"holder": "intruder", "held_until": day9}).Error; err != nil {
		t.Fatalf("steal lease: %v", err)
	}
	if n := s.settleDay(ctx, "2026-12-08", false); n != 0 {
		t.Fatalf("settle with lost lease wrote %d bills, want 0（栅栏拦下）", n)
	}
	var bills int64
	db.Model(&models.SettlementBill{}).Count(&bills)
	if bills != 0 {
		t.Fatalf("bills = %d, want 0（丢租约的轮不得落账）", bills)
	}

	// 重新接管（旧租约已过期）：写账恢复
	if !l.Acquire(now) {
		t.Fatal("reacquire = false")
	}
	if n := s.settleDay(ctx, "2026-12-08", false); n != 3 {
		t.Fatalf("settle with held lease wrote %d bills, want 3", n)
	}
}

// settleDay 逐供应商写账的补偿语义：一家的账单已结算（冻结，财务事实）
// 只跳过自己，同轮其他供应商照常出账——单家失败不拦整窗，冻结家留给显
// 式调整流程。
func TestSettlementSettleDayContinuesPastFrozenSupplier(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()

	// 预先冻结 supplier1 的账单（已结算态），其余两家不存在的账单照常出
	frozen := models.SettlementBill{
		SupplierUserId: 101, BillDate: "2026-12-08",
		UsageUsd: 99.5, AmountUsd: 99.5, SettlementId: 1,
	}
	if err := db.Create(&frozen).Error; err != nil {
		t.Fatalf("seed frozen bill: %v", err)
	}
	if n := s.settleDay(ctx, "2026-12-08", true); n != 2 {
		t.Fatalf("settleDay wrote %d bills, want 2（冻结家跳过，其余照出）", n)
	}
	var bill1 models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-08").First(&bill1).Error; err != nil {
		t.Fatalf("load frozen bill: %v", err)
	}
	if bill1.UsageUsd != 99.5 || bill1.SettlementId != 1 {
		t.Fatalf("frozen bill mutated: %+v（已结算账单是财务事实，不得改写）", bill1)
	}
	for _, id := range []int{102, 103} {
		var b models.SettlementBill
		if err := db.Where("supplier_user_id = ? AND bill_date = ?", id, "2026-12-08").First(&b).Error; err != nil {
			t.Fatalf("supplier %d bill missing: %v（单家冻结不得拦其他家）", id, err)
		}
	}
}

// 窗外对账读数清场：补账窗（7 天）之外的读数全删（含 deferred——死掉的
// 落痕也是误导）；补账窗内、重算窗（2 天）外的 ok/diff 删（不再有轮触碰
// 它们）；deferred 在补账窗内豁免（「为什么这天没账」的活落痕）。
func TestSettlementStaleReconcileReadingsCleared(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	day8, day9 := billDay(t, "2026-12-08")
	s.nowf = func() int64 { return day9 + 12*3600 } // latest = 12-08；reFloor=12-07，bfFloor=12-02

	// 闸门堵住（游标停在 12-08 日内）：整窗让路，只做读数清场与让路落痕
	chanId := 1
	if err := db.Create(&models.SupplyKeyChannel{
		Model: commonmodels.Model{Id: 1}, SupplyKeyId: 1, SiteId: 1,
		NewapiChannelId: &chanId, State: "created",
	}).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	if err := db.Create(&models.KeyLogCursor{
		SiteId: 1, CursorAt: day8 + 3600, BacklogFrom: 0, LastRunAt: day9,
	}).Error; err != nil {
		t.Fatalf("seed cursor: %v", err)
	}
	stale := []models.SettlementReconcile{
		{SiteId: 1, BillDate: "2026-12-01", Status: models.SettleReconcileOK},       // < bfFloor(12-02)：删
		{SiteId: 1, BillDate: "2026-11-30", Status: models.SettleReconcileDeferred}, // < bfFloor 的让路落痕：也删（死落痕同误导）
		{SiteId: 1, BillDate: "2026-12-06", Status: models.SettleReconcileOK},       // 补账窗内、重算窗外：删
		{SiteId: 1, BillDate: "2026-12-05", Status: models.SettleReconcileDeferred}, // 补账窗内的让路落痕：豁免
		{SiteId: 1, BillDate: "2026-12-08", Status: models.SettleReconcileOK},       // 当前重算窗：翻正为让路落痕
	}
	for i := range stale {
		if err := db.Create(&stale[i]).Error; err != nil {
			t.Fatalf("seed reconcile %s/%s: %v", stale[i].BillDate, stale[i].Status, err)
		}
	}

	if n := s.Round(context.Background()); n != 0 {
		t.Fatalf("round wrote %d bills, want 0（闸门堵住整窗让路）", n)
	}
	var gated models.SettlementReconcile
	if err := db.Where("site_id = ? AND bill_date = ?", 1, "2026-12-08").First(&gated).Error; err != nil {
		t.Fatalf("current-window reading lost: %v", err)
	}
	if gated.Status != models.SettleReconcileDeferred {
		t.Fatalf("gated day reading = %s, want deferred（让路读数翻正为落痕）", gated.Status)
	}
	var deferredKeep int64
	db.Model(&models.SettlementReconcile{}).
		Where("site_id = ? AND bill_date = ? AND status = ?", 1, "2026-12-05", models.SettleReconcileDeferred).
		Count(&deferredKeep)
	if deferredKeep != 1 {
		t.Fatalf("in-window deferred reading = %d, want 1（补账窗内豁免）", deferredKeep)
	}
	var gone int64
	db.Model(&models.SettlementReconcile{}).
		Where("bill_date IN ? AND status = ?", []string{"2026-12-01", "2026-12-06"}, models.SettleReconcileOK).Count(&gone)
	if gone != 0 {
		t.Fatalf("out-of-window ok readings survived, want deleted（死读数清场）")
	}
	var old int64
	db.Model(&models.SettlementReconcile{}).Where("bill_date IN ?", []string{"2026-11-30", "2026-12-01"}).Count(&old)
	if old != 0 {
		t.Fatalf("pre-backfill readings survived, want deleted（补账窗外全清，deferred 不豁免）")
	}
	// 让路落痕照常在写（12-08 是本轮 deferred 日期之一）
	var fresh int64
	db.Model(&models.SettlementReconcile{}).
		Where("site_id = ? AND bill_date = ? AND status = ?", 1, "2026-12-08", models.SettleReconcileDeferred).
		Count(&fresh)
	if fresh != 1 {
		t.Fatalf("deferred trace for gated day = %d, want 1", fresh)
	}
}

// Settle 审计的金额口径：落单成功的审计行 Detail 带上人工结算金额、子表
// Σ 与两者的差额——财务自由裁量（amount 可手改）从此有痕，审计行不再只
// 记「谁点了结算」。
func TestSettlementSettleAuditCarriesAmountDiff(t *testing.T) {
	db := settlementsDB(t)
	if err := db.AutoMigrate(&models.AuditLog{}); err != nil {
		t.Fatalf("migrate audit: %v", err)
	}
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()
	if _, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil {
		t.Fatalf("run daily: %v", err)
	}
	var bills []models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-08").Find(&bills).Error; err != nil {
		t.Fatalf("load bills: %v", err)
	}
	ids := make([]int, 0, len(bills))
	for i := range bills {
		ids = append(ids, bills[i].Id)
	}
	out := dto.SettlementOrderView{}
	// 人工金额 999：远离子表 Σ（约 13.3），差额即自由裁量的事实
	if err := s.Settle(ctx, 101, ids, 7.0, 999.0, "手工核定", 1, &out); err != nil {
		t.Fatalf("settle: %v", err)
	}

	var row models.AuditLog
	if err := db.Where("action = ?", "settlement.settle").First(&row).Error; err != nil {
		t.Fatalf("audit row missing: %v（落单成功必须留痕）", err)
	}
	if !row.Success || row.TargetType != "settlement_order" || row.TargetId == "" {
		t.Fatalf("audit row = success %v target %s/%s", row.Success, row.TargetType, row.TargetId)
	}
	var detail map[string]any
	if err := json.Unmarshal([]byte(row.Detail), &detail); err != nil {
		t.Fatalf("detail json: %v", err)
	}
	amount, _ := detail["amount"].(float64)
	itemsAmount, _ := detail["items_amount"].(float64)
	diff, _ := detail["amount_diff"].(float64)
	if amount != 999 {
		t.Fatalf("detail amount = %v, want 999", detail["amount"])
	}
	// 自洽：amount − items_amount == amount_diff（量化到 6 位小数）
	if math.Abs(diff-(amount-itemsAmount)) > 0.001 {
		t.Fatalf("amount_diff = %v, want amount − items_amount (%v − %v)", diff, amount, itemsAmount)
	}
	if itemsAmount <= 0 || itemsAmount >= 999 {
		t.Fatalf("items_amount = %v, want 子表 Σ（>0 且 < 999）", detail["items_amount"])
	}
	if _, ok := detail["supplier_user_id"]; !ok {
		t.Fatalf("detail = %v, want supplier_user_id", detail)
	}
}
