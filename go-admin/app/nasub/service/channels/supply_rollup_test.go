package channels

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
)

// 上传主表（批次）的子表汇总口径：已用 = 子表渠道 cached_used_quota 合计
// （**含软删**——消耗事实不随删除消失）。已结不落库：由 supplySettled 从
// 已结算日账单面额现算（经渠道回链，含软删渠道），待结 = 已用 − 已结。
// 测试直接打聚合 SQL（sqlite 内存库）。
var rollupDBRun atomic.Int64

func TestSupplyAggregates(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), rollupDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Channel{}, &models.Supply{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	seed := func(id int, supplyID *int, quota float64, deleted int64) {
		t.Helper()
		q := quota
		ch := models.Channel{Id: id, OwnerUserId: 1, CachedUsedQuota: &q}
		if supplyID != nil {
			ch.SupplyId = supplyID
		}
		if err := db.Create(&ch).Error; err != nil {
			t.Fatalf("seed channel %d: %v", id, err)
		}
		if deleted > 0 { // 软删走列更新：消耗事实不随删除消失，汇总须含软删
			if err := db.Exec("UPDATE nasub_channel SET deleted_at = ? WHERE id = ?", deleted, id).Error; err != nil {
				t.Fatalf("seed deleted channel %d: %v", id, err)
			}
		}
	}
	s11, s12, sNone := 11, 12, 0
	// 批次 11：3.5 + 1.5（软删，仍计）+ 0.25 = 5.25；无主渠道不参与
	seed(101, &s11, 3.5, 0)
	seed(102, &s11, 1.5, 1700000000000)
	seed(103, &s11, 0.25, 0)
	seed(104, &s12, 7, 0)
	seed(105, nil, 9, 0)

	used, counts, err := supplyAggregates(context.Background(), db, []int{s11, s12, sNone})
	if err != nil {
		t.Fatalf("supplyAggregates: %v", err)
	}
	if v := used[11]; v != 5.25 {
		t.Fatalf("批次 11 已用应 5.25（含软删 1.5）, 得 %v", v)
	}
	if v := counts[11]; v != 3 {
		t.Fatalf("批次 11 渠道数应 3, 得 %v", v)
	}
	if v := used[12]; v != 7 {
		t.Fatalf("批次 12 已用应 7, 得 %v", v)
	}
	if _, ok := used[sNone]; ok {
		t.Fatalf("supply_id NULL/0 的渠道不应进任何批次汇总")
	}
}

func TestSupplyRollupsAssembleViews(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), rollupDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Channel{}, &models.Supply{}, &models.SettleBill{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&models.Supply{Id: 21, Label: "客户A", Type: 1, Models: "gpt-4o", KeyCount: 3}).Error; err != nil {
		t.Fatalf("seed supply: %v", err)
	}
	quota := 2.0
	sid := 21
	if err := db.Create(&models.Channel{Id: 201, OwnerUserId: 1, SupplyId: &sid, CachedUsedQuota: &quota}).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	// 已结 0.75 由已结算日账单现算（经渠道回链到批次），待结 = 已用 − 已结
	if err := db.Create(&models.SettleBill{OwnerUserId: 1, ChannelId: 201,
		BillDate: "2026-01-01", FaceUsd: 0.75, Status: models.BillSettled}).Error; err != nil {
		t.Fatalf("seed settled bill: %v", err)
	}

	ms := []Mapping{{ChannelID: 201, SupplyID: 21}, {ChannelID: 202}} // 202 无主表
	// 主站点单位 1000：已用 = 2.0/1000，低于已结 → 待结截 0（列表口径）
	pools := connection.Fixed(&connection.Pool{ID: 1, QuotaPerUnit: 1000})
	rollups := supplyRollups(context.Background(), db, pools, ms)
	if len(rollups) != 1 {
		t.Fatalf("只应有批次 21 一条汇总, 得 %d 条", len(rollups))
	}
	r := rollups[0]
	if r.ID != 21 || r.Label != "客户A" || r.KeyCount != 3 || r.Channels != 1 {
		t.Fatalf("汇总行字段不对: %+v", r)
	}
	if r.Settled != 0.75 {
		t.Fatalf("已结应现算自已结算账单 0.75, 得 %v", r.Settled)
	}
	if r.Used != 2.0/1000.0 || r.Pending != 0 {
		t.Fatalf("已用应 %v、已用<已结时待结应截 0, 得 used=%v pending=%v", 2.0/1000.0, r.Used, r.Pending)
	}
	// 已用高于已结的正常差值：待结 = 已用 − 已结（读时计算，不落库）
	if err := db.Model(&models.SettleBill{}).Where("channel_id = 201").Update("face_usd", 0.001).Error; err != nil {
		t.Fatalf("update bill face: %v", err)
	}
	r = supplyRollups(context.Background(), db, pools, ms)[0]
	if r.Pending != 2.0/1000.0-0.001 {
		t.Fatalf("待结应 = 已用 − 已结 = %v, 得 %v", 2.0/1000.0-0.001, r.Pending)
	}
	// 批次口径的已结算账单按 supply_id 直接归批（不经渠道回链），与存量渠道
	// 账单相加。
	if err := db.Create(&models.SettleBill{OwnerUserId: 1, SupplyId: 21, SupplyLabel: "客户A",
		BillDate: "2026-02-02", FaceUsd: 0.0005, PayableUsd: 0.00025, Status: models.BillSettled}).Error; err != nil {
		t.Fatalf("seed settled batch bill: %v", err)
	}
	if got := supplySettled(context.Background(), db, []int{21})[21]; got != 0.001+0.0005 {
		t.Fatalf("已结应 = 存量渠道账单 0.001 + 批次账单 0.0005, 得 %v", got)
	}
	// 已结转的旧行不再计入（它的金额已在期初批次账单里）。
	if err := db.Model(&models.SettleBill{}).Where("supply_id = ?", 21).Update("status", models.BillRolled).Error; err != nil {
		t.Fatalf("roll the batch bill: %v", err)
	}
	if got := supplySettled(context.Background(), db, []int{21})[21]; got != 0.001 {
		t.Fatalf("已结应只剩存量渠道账单 0.001, 得 %v", got)
	}
	// pools=nil 时主站点单位未知，已用按 0 处理（可读性优先于猜数），待结截 0
	if got := supplyRollups(context.Background(), db, nil, ms)[0]; got.Used != 0 || got.Pending != 0 {
		t.Fatalf("无主站点单位时已用应为 0, 得 used=%v pending=%v", got.Used, got.Pending)
	}
	// 全部无主表：空数组而非 nil（前端判定更稳）
	if got := supplyRollups(context.Background(), db, nil, []Mapping{{ChannelID: 202}}); got == nil || len(got) != 0 {
		t.Fatalf("无批次时应返回空数组, 得 %#v", got)
	}
}

func TestSupplyStatusCounts(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), rollupDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Channel{}, &models.Supply{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	seed := func(id int, supplyID *int, cached *int, want int, deleted int64) {
		t.Helper()
		ch := models.Channel{Id: id, OwnerUserId: 1, WantStatus: want}
		if supplyID != nil {
			ch.SupplyId = supplyID
		}
		if cached != nil {
			ch.CachedStatus = cached
		}
		if err := db.Create(&ch).Error; err != nil {
			t.Fatalf("seed channel %d: %v", id, err)
		}
		if deleted > 0 { // 软删渠道不参与状态计数（明细弹窗的行不含软删）
			if err := db.Exec("UPDATE nasub_channel SET deleted_at = ? WHERE id = ?", deleted, id).Error; err != nil {
				t.Fatalf("seed deleted channel %d: %v", id, err)
			}
		}
	}
	s11, sNone := 31, 0
	one, two, three, zero := 1, 2, 3, 0
	// 批次 31：启用 2（含快照 0 的意向兜底）+ 停用 1（软删不计）+ 自动禁用 1
	seed(301, &s11, &one, 1, 0)
	seed(302, &s11, nil, 1, 0) // 从未被读（NULL 快照）→ 退回 want_status=1
	seed(303, &s11, &three, 1, 0)
	seed(304, &s11, &two, 1, 1700000000000)
	seed(305, &s11, &zero, 2, 0) // 快照 0 视同未读 → 意向 2
	seed(306, nil, &one, 1, 0)

	counts, err := supplyStatusCounts(context.Background(), db, []int{s11, sNone})
	if err != nil {
		t.Fatalf("supplyStatusCounts: %v", err)
	}
	if counts[31][1] != 2 {
		t.Fatalf("批次 31 启用应 2, 得 %v", counts[31][1])
	}
	if counts[31][3] != 1 {
		t.Fatalf("批次 31 自动禁用应 1, 得 %v", counts[31][3])
	}
	if counts[31][2] != 1 { // 305 的快照 0 意向兜底；软删的 304 不计
		t.Fatalf("批次 31 停用应 1（软删不计）, 得 %v", counts[31][2])
	}
	if len(counts[31]) != 3 {
		t.Fatalf("批次 31 应只有启用/停用/自动禁用三档, 得 %v", counts[31])
	}
	if _, ok := counts[sNone]; ok {
		t.Fatalf("supply_id NULL/0 的渠道不应进任何批次状态计数")
	}
}
