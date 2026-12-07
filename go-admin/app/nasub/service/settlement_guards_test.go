package service

import (
	"context"
	"testing"
	"time"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

// 结算登记的守卫：汇率随流水冻结、是自动支付金额的换算依据，量级错误把折
// 算永久带歪——0（未填）放行，其余限 0.1–100。对账单与结账明细的期间流水
// 不设总量上限，分页翻到空页为止：Limit 的静默截断会让长流水供应商的合计
// 与明细永远差一截，这里验证跨页读全。
func TestRecordSettlementRateBounds(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	seedFamilyUser(t, db, 681, "d", 1)
	seedFamilyProfile(t, db, 681, models.LevelSupplier)
	e := &Suppliers{}
	e.Orm = db
	caller := channels.Caller{UserID: 1, Username: "admin", AllData: true}
	for _, bad := range []float64{-6.7, 0.05, 0.09, 100.01, 6700} {
		if err := e.RecordSettlement(ctx, caller, dto.SettlementReq{Id: 681, AmountUsd: 1, ExchangeRate: bad}, 1, "admin"); err == nil {
			t.Fatalf("rate %v must be rejected", bad)
		}
	}
	for _, good := range []float64{0, 0.1, 6.7, 100} {
		if err := e.RecordSettlement(ctx, caller, dto.SettlementReq{Id: 681, AmountUsd: 1, ExchangeRate: good}, 1, "admin"); err != nil {
			t.Fatalf("rate %v must pass: %v", good, err)
		}
	}
}

func TestStatementPaymentsReadWholeWindow(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	seedFamilyUser(t, db, 691, "d", 1)
	seedFamilyProfile(t, db, 691, models.LevelSupplier)
	// 分页粒度收到测试量级：一页 2 条——5 笔流水跨 3 页。
	oldPage := statementPaymentPage
	statementPaymentPage = 2
	t.Cleanup(func() { statementPaymentPage = oldPage })
	for i := 0; i < 5; i++ {
		if err := db.Create(&models.Settlement{UserId: 691, AmountUsd: 1, ExchangeRate: 6.7}).Error; err != nil {
			t.Fatalf("seed payment %d: %v", i, err)
		}
	}
	e := &Suppliers{}
	e.Orm = db
	caller := channels.Caller{UserID: 1, Username: "admin", AllData: true}
	now := time.Now().Unix()
	out := dto.Statement{}
	if err := e.Statement(ctx, caller, 691, now-3600, now+3600, &out); err != nil {
		t.Fatalf("statement: %v", err)
	}
	// 无总量上限：跨 3 页全部读回，合计不少算，无任何截断标记。
	if len(out.Payments) != 5 || out.PeriodSettledUsd != 5 {
		t.Fatalf("payments = %d rows sum %v, want 5/5", len(out.Payments), out.PeriodSettledUsd)
	}

	// 结账明细（reconciliationOf）同一套分页：5 笔全部读回。
	var own dto.OwnSettlements
	if err := reconciliationOf(ctx, db, 691, &own); err != nil {
		t.Fatalf("reconciliation: %v", err)
	}
	if len(own.Payments) != 5 {
		t.Fatalf("trail payments = %d rows, want 5 (no silent cap)", len(own.Payments))
	}
}
