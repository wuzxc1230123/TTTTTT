package service

import (
	"context"
	"testing"
	"time"

	"go-admin/app/nasub/models"
)

// 账单「折扣审批中」标记：冻结时点该分组有待审批申请——本张按现价（分组
// 折扣）冻结并标记 RatePending；申请通过后自下一张账起按新折扣计价、不再
// 标记。让供应商核对账单时知道「这张的折扣会变」，而不是把旧价当定论。
func TestFreezeBillRatePendingMarker(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	day := time.Now().UTC()
	defer func(orig func() time.Time) { dailyNow = orig }(dailyNow)
	dailyNow = func() time.Time { return day }
	seedFamilyUser(t, db, 731, "p", 1)
	seedFamilyProfile(t, db, 731, models.LevelSupplier)
	tplID := seedBillTemplate(t, db, "tpl-pending", 1, 0.5)
	g := templateGroupID(t, db, tplID)
	_, chs := seedBillBatch(t, db, 1, 731, g, "pending-mark", 40)
	// 待审批申请（未通过）：现价仍是分组折扣 0.5，但冻结须打上标记。
	if err := db.Create(&models.RateApply{ChannelGroupId: g, OwnerUserId: 731,
		Rate: 0.4, Status: models.RateApplyPending}).Error; err != nil {
		t.Fatalf("seed pending apply: %v", err)
	}

	if n, err := FreezeDailyBills(ctx, db); err != nil || n != 1 {
		t.Fatalf("freeze = %d bills err %v, want 1/nil", n, err)
	}
	b := latestBill(t, db, 1)
	if !b.RatePending || b.Rate != 0.5 {
		t.Fatalf("bill = ratePending %v rate %v, want true/0.5 (pending does not change the price)", b.RatePending, b.Rate)
	}

	// 审批通过：下一张账按新折扣 0.4 计价，且不再标记（现价已是定论）。
	if err := db.Model(&models.RateApply{}).Where("channel_group_id = ?", g).
		Update("status", models.RateApplyApproved).Error; err != nil {
		t.Fatalf("approve: %v", err)
	}
	day = day.AddDate(0, 0, 1)
	setChannelQuota(t, db, chs[0], 80)
	if n, err := FreezeDailyBills(ctx, db); err != nil || n != 1 {
		t.Fatalf("freeze 2 = %d bills err %v, want 1/nil", n, err)
	}
	if b = latestBill(t, db, 1); b.RatePending || b.Rate != 0.4 {
		t.Fatalf("bill after approval = ratePending %v rate %v, want false/0.4", b.RatePending, b.Rate)
	}
}
