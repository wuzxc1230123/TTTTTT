package service

import (
	"context"
	"testing"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

type billState struct {
	Status       int
	SettlementId int
	SettledAt    *int64
}

// 冲正的账单去向。此前只有「未结→已结」一个方向：全额冲销后账单仍挂在原
// 流水上算已结算——已结照算、待结被低估，账单也没法再被勾选。
//   - 部分冲销（折让调整）不动账单；
//   - 多次部分冲销凑成全额，最后一次把原记录结清的批次账单放回未结算，
//     对账口径（已结 = 已结算账单的面额）随之回落，账单可以再次勾选；
//   - 存量渠道口径的账单（supply_id = 0）勾选框里不列，保持为只读痕迹。
func TestFullReversalReopensTheBills(t *testing.T) {
	db := familyDB(t)
	e := &Suppliers{}
	e.Orm = db
	ctx := context.Background()
	seedFamilyUser(t, db, 701, "s", 1)
	seedFamilyProfile(t, db, 701, models.LevelSupplier)
	admin := channels.Caller{UserID: 1, AllData: true}

	batch := []models.SettleBill{
		{OwnerUserId: 701, SupplyId: 7, BillDate: "2026-12-04", Status: models.BillUnsettled, FaceUsd: 10, PayableUsd: 8},
		{OwnerUserId: 701, SupplyId: 7, BillDate: "2026-12-05", Status: models.BillUnsettled, FaceUsd: 20, PayableUsd: 16},
	}
	for i := range batch {
		if err := db.Create(&batch[i]).Error; err != nil {
			t.Fatalf("seed bill: %v", err)
		}
	}
	legacy := models.SettleBill{OwnerUserId: 701, SupplyId: 0, ChannelId: 9, BillDate: "2026-11-01",
		Status: models.BillUnsettled, FaceUsd: 5, PayableUsd: 5}
	if err := db.Create(&legacy).Error; err != nil {
		t.Fatalf("seed legacy bill: %v", err)
	}
	ids := []int{int(batch[0].Id), int(batch[1].Id)}

	if err := e.RecordSettlement(ctx, admin, dto.SettlementReq{Id: 701, AmountUsd: 24, BillIds: ids}, 1, "admin"); err != nil {
		t.Fatalf("settle: %v", err)
	}
	var pay models.Settlement
	if err := db.Where("reverses_id = 0").Order("id DESC").First(&pay).Error; err != nil {
		t.Fatalf("read payment: %v", err)
	}
	// 存量账单挂到这笔流水上（老数据形态），回开时不该被带走
	if err := db.Model(&models.SettleBill{}).Where("id = ?", legacy.Id).
		Updates(map[string]any{"status": models.BillSettled, "settlement_id": pay.Id, "settled_at": 1}).Error; err != nil {
		t.Fatalf("attach legacy bill: %v", err)
	}
	settledFace := func() float64 {
		t.Helper()
		var out dto.OwnSettlements
		if err := reconciliationOf(ctx, db, 701, &out); err != nil {
			t.Fatalf("reconcile: %v", err)
		}
		return out.SettledUsd
	}
	if got := settledFace(); got != 35 { // 10 + 20 + 5（存量已结算行一并计）
		t.Fatalf("settled face = %.2f, want 35", got)
	}

	// 部分冲销：账单不动，已结口径不动
	if err := e.RecordSettlement(ctx, admin, dto.SettlementReq{Id: 701, ReversesId: pay.Id, AmountUsd: -4, Note: "折让"}, 1, "admin"); err != nil {
		t.Fatalf("partial reversal: %v", err)
	}
	var st billState
	if err := db.Model(&models.SettleBill{}).Select("status, settlement_id, settled_at").Where("id = ?", batch[0].Id).Scan(&st).Error; err != nil {
		t.Fatalf("read bill: %v", err)
	}
	if st.Status != models.BillSettled || st.SettlementId != pay.Id || st.SettledAt == nil {
		t.Fatalf("a partial reversal moved the bill: %+v; want it settled under %d", st, pay.Id)
	}
	if got := settledFace(); got != 35 {
		t.Fatalf("settled face after a partial reversal = %.2f, want 35 (bills untouched)", got)
	}

	// 凑成全额：批次账单回到未结算，存量行留在原流水上
	if err := e.RecordSettlement(ctx, admin, dto.SettlementReq{Id: 701, ReversesId: pay.Id, AmountUsd: -20}, 1, "admin"); err != nil {
		t.Fatalf("reversal to full: %v", err)
	}
	for _, b := range batch {
		if err := db.Model(&models.SettleBill{}).Select("status, settlement_id, settled_at").Where("id = ?", b.Id).Scan(&st).Error; err != nil {
			t.Fatalf("read bill: %v", err)
		}
		if st.Status != models.BillUnsettled || st.SettlementId != 0 || st.SettledAt != nil {
			t.Errorf("bill %d = %+v after a full reversal; want unsettled with no settlement", b.Id, st)
		}
	}
	if err := db.Model(&models.SettleBill{}).Select("status, settlement_id").Where("id = ?", legacy.Id).Scan(&st).Error; err != nil {
		t.Fatalf("read legacy bill: %v", err)
	}
	if st.Status != models.BillSettled || st.SettlementId != pay.Id {
		t.Errorf("legacy bill = %+v; want it left on its payment as read-only history", st)
	}
	if got := settledFace(); got != 5 {
		t.Fatalf("settled face after the full reversal = %.2f, want 5 (only the legacy row)", got)
	}

	// 已超额：原记录净额已为 0，再冲一分都拒
	if err := e.RecordSettlement(ctx, admin, dto.SettlementReq{Id: 701, ReversesId: pay.Id, AmountUsd: -0.01}, 1, "admin"); err == nil {
		t.Fatal("reversing past the original must be rejected")
	}

	// 回开的账单可以再结一次
	if err := e.RecordSettlement(ctx, admin, dto.SettlementReq{Id: 701, AmountUsd: 24, BillIds: ids}, 1, "admin"); err != nil {
		t.Fatalf("settle the reopened bills again: %v", err)
	}
	if got := settledFace(); got != 35 {
		t.Fatalf("settled face after settling again = %.2f, want 35", got)
	}
	var again models.Settlement
	if err := db.Order("id DESC").First(&again).Error; err != nil {
		t.Fatalf("read the new payment: %v", err)
	}
	if err := db.Model(&models.SettleBill{}).Select("status, settlement_id").Where("id = ?", batch[0].Id).Scan(&st).Error; err != nil {
		t.Fatalf("read bill: %v", err)
	}
	if st.Status != models.BillSettled || st.SettlementId != again.Id {
		t.Fatalf("bill = %+v; want it settled under the new payment %d", st, again.Id)
	}
}

// 冲销的校验都在事务里做：目标的归属、「冲销不能再冲」与余额，任何一条不过
// 都不留行。
func TestReversalChecksLeaveNoRowWhenRefused(t *testing.T) {
	db := familyDB(t)
	e := &Suppliers{}
	e.Orm = db
	ctx := context.Background()
	seedFamilyUser(t, db, 711, "a", 1)
	seedFamilyProfile(t, db, 711, models.LevelSupplier)
	seedFamilyUser(t, db, 712, "b", 1)
	seedFamilyProfile(t, db, 712, models.LevelSupplier)
	admin := channels.Caller{UserID: 1, AllData: true}
	if err := e.RecordSettlement(ctx, admin, dto.SettlementReq{Id: 711, AmountUsd: 10}, 1, "admin"); err != nil {
		t.Fatalf("seed payment: %v", err)
	}
	var pay models.Settlement
	db.Where("user_id = ?", 711).Order("id DESC").First(&pay)
	if err := e.RecordSettlement(ctx, admin, dto.SettlementReq{Id: 711, ReversesId: pay.Id, AmountUsd: -10}, 1, "admin"); err != nil {
		t.Fatalf("reverse in full: %v", err)
	}
	var rev models.Settlement
	db.Where("reverses_id = ?", pay.Id).First(&rev)
	// 另一笔还没冲过的付款，给「冲销不能同时勾账单」用
	if err := e.RecordSettlement(ctx, admin, dto.SettlementReq{Id: 712, AmountUsd: 5}, 1, "admin"); err != nil {
		t.Fatalf("seed second payment: %v", err)
	}
	var pay2 models.Settlement
	db.Where("user_id = ?", 712).Order("id DESC").First(&pay2)

	count := func() int64 {
		t.Helper()
		var n int64
		db.Model(&models.Settlement{}).Count(&n)
		return n
	}
	before := count()
	for name, req := range map[string]dto.SettlementReq{
		"positive amount":     {Id: 711, ReversesId: pay.Id, AmountUsd: 1},
		"no such original":    {Id: 711, ReversesId: 999999, AmountUsd: -1},
		"another's original":  {Id: 712, ReversesId: pay.Id, AmountUsd: -1},
		"a reversal reversed": {Id: 711, ReversesId: rev.Id, AmountUsd: -1},
		"past the original":   {Id: 711, ReversesId: pay.Id, AmountUsd: -1},
		"bills with reversal": {Id: 712, ReversesId: pay2.Id, AmountUsd: -1, BillIds: []int{1}},
	} {
		if err := e.RecordSettlement(ctx, admin, req, 1, "admin"); err == nil {
			t.Errorf("%s: accepted, want refused", name)
		}
		if got := count(); got != before {
			t.Fatalf("%s left a row behind: %d rows, want %d", name, got, before)
		}
	}
}
