package service

import (
	"context"
	"errors"
	"testing"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
)

// 供应商管理的写入口（设为 / 修改 / 取消）与折扣审批的可达性：列表按创建
// 链收窄，写入口此前不看调用者——拿到这些路由的非全数据角色可以按 id 改
// 链外账号的密码、审批链外申请。可达性与列表同一条链：非全数据调用者只能
// 动自己创建的账号，别人的读起来跟不存在一样；全数据照旧。
func TestSupplierWritesStayWithinTheCreatorsChain(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	seedFamilyUser(t, db, 9, "narrow-admin", 1)
	seedFamilyUser(t, db, 901, "mine", 9)
	seedFamilyUser(t, db, 902, "theirs", 1)
	s := &Suppliers{}
	s.Orm = db
	narrow := channels.Caller{UserID: 9}
	all := channels.Caller{UserID: 9, AllData: true}

	if err := s.Reachable(ctx, narrow, 901); err != nil {
		t.Fatalf("an account the caller created is out of reach: %v", err)
	}
	theirs, missing := s.Reachable(ctx, narrow, 902), s.Reachable(ctx, narrow, 999)
	var ve ValidationError
	if !errors.As(theirs, &ve) || ve.Error() != "用户不存在" {
		t.Fatalf("another creator's account = %v; want it to read like a missing account", theirs)
	}
	if theirs.Error() != missing.Error() {
		t.Fatalf("another creator's account (%v) and a missing one (%v) read differently", theirs, missing)
	}
	for _, id := range []int{901, 902, 999} {
		if err := s.Reachable(ctx, all, id); err != nil {
			t.Fatalf("all-data reach asked about user %d = %v; want no refusal", id, err)
		}
	}
}

func TestReviewStaysWithinTheCallersReach(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	seedFamilyUser(t, db, 9, "narrow-admin", 1)
	seedFamilyUser(t, db, 901, "mine", 9)
	seedFamilyUser(t, db, 902, "theirs", 1)
	seedFamilyProfile(t, db, 901, models.LevelSupplier)
	seedFamilyProfile(t, db, 902, models.LevelSupplier)
	g := seedGroup(t, db, "g-reach", 1, 1)
	applies := map[string]int{}
	for name, owner := range map[string]int{"mine": 901, "theirs": 902} {
		a := models.RateApply{ChannelGroupId: g, OwnerUserId: owner, Rate: 0.8, Status: models.RateApplyPending}
		if err := db.Create(&a).Error; err != nil {
			t.Fatalf("seed the %s application: %v", name, err)
		}
		applies[name] = a.Id
	}
	s := &RateApplies{}
	s.Orm = db
	narrow := channels.Caller{UserID: 9}
	all := channels.Caller{UserID: 9, AllData: true}

	if err := s.Reachable(ctx, narrow, applies["mine"]); err != nil {
		t.Fatalf("an application of the caller's own supplier is out of reach: %v", err)
	}
	theirs, missing := s.Reachable(ctx, narrow, applies["theirs"]), s.Reachable(ctx, narrow, 99999)
	var ve ValidationError
	if !errors.As(theirs, &ve) || ve.Error() != "申请不存在" {
		t.Fatalf("an application outside the chain = %v; want it to read like a missing one", theirs)
	}
	if theirs.Error() != missing.Error() {
		t.Fatalf("an application outside the chain (%v) and a missing one (%v) read differently", theirs, missing)
	}
	for _, id := range []int{applies["mine"], applies["theirs"], 99999} {
		if err := s.Reachable(ctx, all, id); err != nil {
			t.Fatalf("all-data reach asked about application %d = %v; want no refusal", id, err)
		}
	}
}
