package service

import (
	"context"
	"testing"

	"gorm.io/gorm"
	contractdto "github.com/go-admin-team/go-admin-core/v2/sdk/contract/dto"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

// 管理员按用户直调折扣（供应商管理页折扣弹窗）与分组改价联动：设定 =
// 落一条管理员已通过记录（source=2，解析链一视同仁），撤销 = 作废该
// (用户, 分组) 全部已通过记录——「清除即回落分组价」，读取方零改动；
// 分组改价同事务作废该组全部已通过申请（含总代家族链），待审批保留。

// seedGroup 建一个启用分组（折扣弹窗与改价联动的计价锚点）。
func seedGroup(t *testing.T, db *gorm.DB, name string, channelType int, rate float64) int {
	t.Helper()
	g := models.ChannelGroup{Name: name, ChannelType: channelType, SettleRate: rate, Models: "m", Enabled: true}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("seed group %s: %v", name, err)
	}
	return g.Id
}

func adminCaller() channels.Caller {
	return channels.Caller{UserID: 1, Username: "admin", AllData: true}
}

func userGroupRow(t *testing.T, rows []dto.UserRateGroupRow, groupID int) dto.UserRateGroupRow {
	t.Helper()
	for _, r := range rows {
		if r.GroupId == groupID {
			return r
		}
	}
	t.Fatalf("user rate rows have no group %d", groupID)
	return dto.UserRateGroupRow{}
}

func TestUserRateGrantAndRevoke(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	seedFamilyRole(t, db, "nasub_portal")
	// 总代 802 → 子供应商 801（家族折扣来源）
	seedFamilyUser(t, db, 802, "m", 1)
	seedFamilyUser(t, db, 801, "s", 802)
	seedFamilyProfile(t, db, 802, models.LevelMaster)
	seedFamilyProfile(t, db, 801, models.LevelSupplier)
	g := seedGroup(t, db, "g-direct", 1, 0.9)

	s := &RateApplies{}
	s.Orm = db
	caller := adminCaller()

	// 非供应商目标拒绝。
	if err := s.Grant(ctx, caller, 999, dto.UserRateSetReq{GroupId: g, Rate: 0.5}, 1, "admin"); err == nil {
		t.Fatal("grant to non-supplier must be rejected")
	}
	// 折扣越界拒绝。
	if err := s.Grant(ctx, caller, 801, dto.UserRateSetReq{GroupId: g, Rate: 0}, 1, "admin"); err == nil {
		t.Fatal("grant rate 0 must be rejected")
	}
	if err := s.Grant(ctx, caller, 801, dto.UserRateSetReq{GroupId: g, Rate: 1001}, 1, "admin"); err == nil {
		t.Fatal("grant rate > 1000 must be rejected")
	}
	// 停用分组拒绝。
	disabled := models.ChannelGroup{Name: "g-direct-off", ChannelType: 3, SettleRate: 1, Models: "m", Enabled: false}
	if err := db.Create(&disabled).Error; err != nil {
		t.Fatalf("seed disabled group: %v", err)
	}
	if err := s.Grant(ctx, caller, 801, dto.UserRateSetReq{GroupId: disabled.Id, Rate: 0.5}, 1, "admin"); err == nil {
		t.Fatal("grant on disabled group must be rejected")
	}

	// 家族来源：总代申请通过后，子供应商行显示来源=家族，恢复分组价拒绝。
	if _, _, err := s.Create(ctx, 802, "m", dto.RateApplyCreateReq{ChannelGroupId: g, Rate: 0.7}); err != nil {
		t.Fatalf("master apply: %v", err)
	}
	var masterApply models.RateApply
	if err := db.First(&masterApply, "owner_user_id = ?", 802).Error; err != nil {
		t.Fatalf("load master apply: %v", err)
	}
	if err := s.Review(ctx, masterApply.Id, true, "", 1, "admin"); err != nil {
		t.Fatalf("review master apply: %v", err)
	}
	var rows []dto.UserRateGroupRow
	if err := s.UserGroups(ctx, caller, 801, dto.UserRatesGetPageReq{}, &rows, new(int64)); err != nil {
		t.Fatalf("user groups: %v", err)
	}
	if row := userGroupRow(t, rows, g); row.Rate != 0.7 || row.Source != 3 {
		t.Fatalf("family source: rate=%v source=%d, want 0.7/3", row.Rate, row.Source)
	}
	if err := s.Revoke(ctx, caller, 801, g, 1, "admin"); err == nil {
		t.Fatal("revoke without own rows must be rejected (family-derived rate)")
	}

	// 直调覆盖家族：落管理员已通过记录（source=2），同 (用户,分组) 待审批
	// 申请一并作废。
	if _, _, err := s.Create(ctx, 801, "s", dto.RateApplyCreateReq{ChannelGroupId: g, Rate: 0.5, Reason: "先申请"}); err != nil {
		t.Fatalf("child apply: %v", err)
	}
	if err := s.Grant(ctx, caller, 801, dto.UserRateSetReq{GroupId: g, Rate: 0.6, Note: "直调测试"}, 1, "admin"); err != nil {
		t.Fatalf("grant: %v", err)
	}
	if err := s.UserGroups(ctx, caller, 801, dto.UserRatesGetPageReq{}, &rows, new(int64)); err != nil {
		t.Fatalf("user groups: %v", err)
	}
	row := userGroupRow(t, rows, g)
	if row.Rate != 0.6 || row.Source != models.RateSourceAdmin {
		t.Fatalf("after grant: rate=%v source=%d, want 0.6/2", row.Rate, row.Source)
	}
	if row.ApplyReason != "直调测试" {
		t.Fatalf("grant note lost: %q", row.ApplyReason)
	}
	var pend models.RateApply
	if err := db.First(&pend, "owner_user_id = ? AND channel_group_id = ?", 801, g).Error; err != nil {
		t.Fatalf("load child apply: %v", err)
	}
	if pend.Status != models.RateApplyVoided || pend.ReviewNote != "管理员直调覆盖" {
		t.Fatalf("pending apply after grant: status=%d note=%q, want voided/管理员直调覆盖", pend.Status, pend.ReviewNote)
	}

	// 撤销：作废该用户全部已通过记录（此处一条）。生效价不落分组价而是回
	// 落总代家族折扣 0.7——总代的通过申请仍在，家族规则照常生效；要在总代
	// 身上撤销才能整族回到分组价。
	if err := s.Revoke(ctx, caller, 801, g, 1, "admin"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if err := s.UserGroups(ctx, caller, 801, dto.UserRatesGetPageReq{}, &rows, new(int64)); err != nil {
		t.Fatalf("user groups: %v", err)
	}
	if row := userGroupRow(t, rows, g); row.Rate != 0.7 || row.Source != 3 {
		t.Fatalf("after revoke: rate=%v source=%d, want 0.7/3 (family rate survives)", row.Rate, row.Source)
	}
	var approvedLeft int64
	if err := db.Model(&models.RateApply{}).
		Where("owner_user_id = ? AND channel_group_id = ? AND status = ?", 801, g, models.RateApplyApproved).
		Count(&approvedLeft).Error; err != nil {
		t.Fatalf("count approved: %v", err)
	}
	if approvedLeft != 0 {
		t.Fatalf("approved rows left after revoke: %d", approvedLeft)
	}
	// 在总代身上撤销：家族链整族回落分组价 0.9。
	if err := s.Revoke(ctx, caller, 802, g, 1, "admin"); err != nil {
		t.Fatalf("revoke master: %v", err)
	}
	if err := s.UserGroups(ctx, caller, 801, dto.UserRatesGetPageReq{}, &rows, new(int64)); err != nil {
		t.Fatalf("user groups: %v", err)
	}
	if row := userGroupRow(t, rows, g); row.Rate != 0.9 || row.Source != 0 {
		t.Fatalf("after master revoke: rate=%v source=%d, want 0.9/0", row.Rate, row.Source)
	}
}

func TestGroupRateChangeVoidsApproved(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	seedFamilyRole(t, db, "nasub_portal")
	seedFamilyUser(t, db, 802, "m", 1)
	seedFamilyUser(t, db, 801, "s", 802)
	seedFamilyProfile(t, db, 801, models.LevelSupplier)
	seedFamilyProfile(t, db, 802, models.LevelMaster)
	g := seedGroup(t, db, "g-reset", 1, 0.9)

	rate := &RateApplies{}
	rate.Orm = db
	caller := adminCaller()

	// 两个用户（总代 + 子供应商）各有一条通过申请，子供应商另有待审批一条。
	for _, owner := range []int{802, 801} {
		if _, _, err := rate.Create(ctx, int64(owner), "u", dto.RateApplyCreateReq{ChannelGroupId: g, Rate: 0.5}); err != nil {
			t.Fatalf("apply %d: %v", owner, err)
		}
		var a models.RateApply
		if err := db.Last(&a, "owner_user_id = ? AND channel_group_id = ?", owner, g).Error; err != nil {
			t.Fatalf("load apply %d: %v", owner, err)
		}
		if err := rate.Review(ctx, a.Id, true, "", 1, "admin"); err != nil {
			t.Fatalf("review %d: %v", owner, err)
		}
	}
	if _, _, err := rate.Create(ctx, 801, "s", dto.RateApplyCreateReq{ChannelGroupId: g, Rate: 0.4}); err != nil {
		t.Fatalf("pending apply: %v", err)
	}

	// 改价（0.9 → 0.95）：已通过记录全部作废（家族链一并回落），待审批保留。
	cg := &ChannelGroups{}
	cg.Orm = db
	if err := cg.Update(ctx, dto.ChannelGroupIdReq{Id: g},
		dto.ChannelGroupSaveReq{Name: "g-reset", ChannelType: 1, SettleRate: 0.95, Models: "m"}, 1, "admin"); err != nil {
		t.Fatalf("group update: %v", err)
	}
	var voided []models.RateApply
	if err := db.Where("channel_group_id = ? AND status = ?", g, models.RateApplyVoided).Find(&voided).Error; err != nil {
		t.Fatalf("load voided: %v", err)
	}
	if len(voided) != 2 {
		t.Fatalf("voided rows = %d, want 2", len(voided))
	}
	for _, v := range voided {
		if v.ReviewNote != "分组调价作废" || v.ReviewedBy != 1 || v.ReviewedAt == nil {
			t.Fatalf("voided row note/reviewer wrong: %+v", v)
		}
	}
	var pendingLeft int64
	if err := db.Model(&models.RateApply{}).
		Where("channel_group_id = ? AND status = ?", g, models.RateApplyPending).
		Count(&pendingLeft).Error; err != nil {
		t.Fatalf("count pending: %v", err)
	}
	if pendingLeft != 1 {
		t.Fatalf("pending rows after rate change = %d, want 1 (pending survives)", pendingLeft)
	}
	// 两级用户的生效价都回落新分组价。
	var rows []dto.UserRateGroupRow
	if err := rate.UserGroups(ctx, caller, 801, dto.UserRatesGetPageReq{}, &rows, new(int64)); err != nil {
		t.Fatalf("user groups: %v", err)
	}
	if row := userGroupRow(t, rows, g); row.Rate != 0.95 || row.Source != 0 {
		t.Fatalf("child after rate change: rate=%v source=%d, want 0.95/0", row.Rate, row.Source)
	}
	if row := userGroupRow(t, rows, g); !row.Pending || row.PendingRate != 0.4 {
		t.Fatalf("pending marker lost: %+v", row)
	}

	// 折扣没变的不触发作废（幂等）：再存一次同价，已作废计数不变。
	if err := cg.Update(ctx, dto.ChannelGroupIdReq{Id: g},
		dto.ChannelGroupSaveReq{Name: "g-reset", ChannelType: 1, SettleRate: 0.95, Models: "m"}, 1, "admin"); err != nil {
		t.Fatalf("group update same rate: %v", err)
	}
	var voidedCount int64
	if err := db.Model(&models.RateApply{}).
		Where("channel_group_id = ? AND status = ?", g, models.RateApplyVoided).
		Count(&voidedCount).Error; err != nil {
		t.Fatalf("count voided: %v", err)
	}
	if voidedCount != 2 {
		t.Fatalf("same-rate update must not void more: voided=%d", voidedCount)
	}
}

func TestReviewNotePersists(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	seedFamilyRole(t, db, "nasub_portal")
	seedFamilyUser(t, db, 801, "s", 1)
	seedFamilyProfile(t, db, 801, models.LevelSupplier)
	g := seedGroup(t, db, "g-note", 1, 1)

	s := &RateApplies{}
	s.Orm = db
	id, _, err := s.Create(ctx, 801, "s", dto.RateApplyCreateReq{ChannelGroupId: g, Rate: 0.5})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if err := s.Review(ctx, id, false, "折扣过低，不通过", 1, "admin"); err != nil {
		t.Fatalf("review: %v", err)
	}
	var row models.RateApply
	if err := db.First(&row, id).Error; err != nil {
		t.Fatalf("load apply: %v", err)
	}
	if row.Status != models.RateApplyRejected || row.ReviewNote != "折扣过低，不通过" {
		t.Fatalf("reject note: status=%d note=%q", row.Status, row.ReviewNote)
	}
	// 列表行带出来源与备注。
	var list []dto.RateApplyView
	if err := s.Own(ctx, 801, dto.OwnRateAppliesGetPageReq{Status: models.RateApplyRejected}, &list, new(int64)); err != nil {
		t.Fatalf("own list: %v", err)
	}
	if len(list) != 1 || list[0].ReviewNote != "折扣过低，不通过" || list[0].Source != models.RateSourceApply {
		t.Fatalf("own list row: %+v", list)
	}
}

func TestUserGroupsPagingAndFilter(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	seedFamilyRole(t, db, "nasub_portal")
	seedFamilyUser(t, db, 801, "s", 1)
	seedFamilyProfile(t, db, 801, models.LevelSupplier)
	seedGroup(t, db, "g-page-1", 1, 0.9)
	seedGroup(t, db, "g-page-2", 2, 0.8)
	g3 := seedGroup(t, db, "g-page-3", 3, 1)

	s := &RateApplies{}
	s.Orm = db
	caller := adminCaller()
	var count int64

	// 分页切片：pageSize=2 的第 2 页只剩一条（id 序最后一组）。
	var rows []dto.UserRateGroupRow
	if err := s.UserGroups(ctx, caller, 801,
		dto.UserRatesGetPageReq{Pagination: dto.Pagination{Pagination: contractdto.Pagination{PageIndex: 2, PageSize: 2}}},
		&rows, new(int64)); err != nil {
		t.Fatalf("user groups page 2: %v", err)
	}
	if len(rows) != 1 || rows[0].GroupId != g3 {
		t.Fatalf("page 2 rows = %+v, want only group %d", rows, g3)
	}

	// 全量：count 与行数一致，不随信封截断。
	var all []dto.UserRateGroupRow
	if err := s.UserGroups(ctx, caller, 801, dto.UserRatesGetPageReq{}, &all, &count); err != nil {
		t.Fatalf("user groups all: %v", err)
	}
	if count != 3 || len(all) != 3 {
		t.Fatalf("all rows = %d count = %d, want 3/3", len(all), count)
	}

	// group_id 过滤：只回该启用分组，count 同步收窄。
	var one []dto.UserRateGroupRow
	if err := s.UserGroups(ctx, caller, 801, dto.UserRatesGetPageReq{GroupId: all[0].GroupId}, &one, &count); err != nil {
		t.Fatalf("user groups filter: %v", err)
	}
	if count != 1 || len(one) != 1 || one[0].GroupId != all[0].GroupId {
		t.Fatalf("filtered rows = %+v count = %d, want group %d only", one, count, all[0].GroupId)
	}

	// 越界页：空列表但 count 不丢，前端空态判断要用总数。
	var empty []dto.UserRateGroupRow
	if err := s.UserGroups(ctx, caller, 801,
		dto.UserRatesGetPageReq{Pagination: dto.Pagination{Pagination: contractdto.Pagination{PageIndex: 9}}},
		&empty, &count); err != nil {
		t.Fatalf("user groups overflow page: %v", err)
	}
	if len(empty) != 0 || count != 3 {
		t.Fatalf("overflow page rows = %d count = %d, want 0/3", len(empty), count)
	}
}
