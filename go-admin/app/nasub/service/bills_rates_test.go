package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

// 每日出账、结算与特殊折扣申请：账单的粒度是上传批次（渠道主表
// nasub_supply），主行的出账水位是节点（有增量才出账，账单落库与水位推进
// 同事务），折扣在记账时点冻结（通过的分组折扣申请 > 分组折扣 > 1，总代的
// 申请覆盖家族），结算 = 勾选账单置为已结算并指向结账流水，全有或全无。
// 折扣按渠道分组配置（种子在 ChannelGroup），模板只用来给渠道定类型。

func seedBillChannel(t *testing.T, db *gorm.DB, id, owner int, tplID *int, quota float64) {
	t.Helper()
	if err := db.Create(&models.Channel{Id: id, OwnerUserId: owner, AdminId: createByOf(t, db, owner),
		TemplateId: tplID, CachedUsedQuota: &quota}).Error; err != nil {
		t.Fatalf("seed bill channel %d: %v", id, err)
	}
}

// seedBillTemplate 建模板并绑定其渠道类型的分组（折扣随模板的绑定走，
// 一个类型可挂多个分组，这里取该类型最早的一个）；类型未入组则现建一个
// 分组。同一测试内同类型的多次播种折扣须一致——都落在同一个分组上。
func seedBillTemplate(t *testing.T, db *gorm.DB, name string, channelType int, rate float64) int {
	t.Helper()
	var g models.ChannelGroup
	err := db.Where("channel_type = ?", channelType).Order("id").First(&g).Error
	switch {
	case err == nil:
		if err := db.Model(&g).Update("settle_rate", rate).Error; err != nil {
			t.Fatalf("seed group rate %d: %v", channelType, err)
		}
	case errors.Is(err, gorm.ErrRecordNotFound):
		g = models.ChannelGroup{Name: fmt.Sprintf("seed-g-%d", channelType), ChannelType: channelType,
			SettleRate: rate, Enabled: true}
		if err := db.Create(&g).Error; err != nil {
			t.Fatalf("seed group %d: %v", channelType, err)
		}
	default:
		t.Fatalf("seed group %d: %v", channelType, err)
	}
	tpl := models.Template{Name: name, ChannelType: channelType, GroupIds: strconv.Itoa(g.Id)}
	if err := db.Create(&tpl).Error; err != nil {
		t.Fatalf("seed template %s: %v", name, err)
	}
	return int(tpl.Id)
}

// templateGroupID answers the group a seeded template is bound to（特殊折扣
// 申请按分组提交，测试据模板反查分组 id；绑定集合多选，这里取首个）。
func templateGroupID(t *testing.T, db *gorm.DB, tplID int) int {
	t.Helper()
	var raw string
	if err := db.Raw("SELECT group_ids FROM nasub_template WHERE id = ?", tplID).Scan(&raw).Error; err != nil {
		t.Fatalf("template %d group: %v", tplID, err)
	}
	gids := channels.GroupIdList(raw)
	if len(gids) == 0 {
		t.Fatalf("template %d has no bound group (group_ids=%q)", tplID, raw)
	}
	return gids[0]
}

// ── 批次种子：出账与结算读的是渠道主表 ────────────────────────────

var batchChannelSeq = 20000

// seedBillBatch 建一个上传批次（渠道主表）并挂上给定用量的子渠道，返回
// 批次行与渠道 id。
func seedBillBatch(t *testing.T, db *gorm.DB, id, owner, groupID int, label string, quotas ...float64) (models.Supply, []int) {
	t.Helper()
	s := models.Supply{Id: id, OwnerUserId: owner, AdminId: createByOf(t, db, owner),
		Label: label, Type: 1, GroupID: groupID, Status: 1}
	if err := db.Create(&s).Error; err != nil {
		t.Fatalf("seed batch %d: %v", id, err)
	}
	ids := make([]int, 0, len(quotas))
	for _, q := range quotas {
		batchChannelSeq++
		quota := q
		// 子渠道带归属人：对账三数按归属人家庭汇总渠道读数。
		if err := db.Create(&models.Channel{Id: batchChannelSeq, OwnerUserId: s.OwnerUserId, AdminId: s.AdminId,
			SupplyId: &s.Id, CachedUsedQuota: &quota}).Error; err != nil {
			t.Fatalf("seed channel of batch %d: %v", id, err)
		}
		ids = append(ids, batchChannelSeq)
	}
	return s, ids
}

// setChannelQuota moves a channel's snapshot counter (the worker's refresh does this).
func setChannelQuota(t *testing.T, db *gorm.DB, id int, quota float64) {
	t.Helper()
	if err := db.Model(&models.Channel{}).Where("id = ?", id).Update("cached_used_quota", quota).Error; err != nil {
		t.Fatalf("set quota of channel %d: %v", id, err)
	}
}

func batchOf(t *testing.T, db *gorm.DB, id int) models.Supply {
	t.Helper()
	var s models.Supply
	if err := db.Where("id = ?", id).First(&s).Error; err != nil {
		t.Fatalf("read batch %d: %v", id, err)
	}
	return s
}

// latestBill answers a batch's newest bill.
func latestBill(t *testing.T, db *gorm.DB, supplyID int) models.SettleBill {
	t.Helper()
	var b models.SettleBill
	if err := db.Where("supply_id = ?", supplyID).Order("id DESC").First(&b).Error; err != nil {
		t.Fatalf("read bills of batch %d: %v", supplyID, err)
	}
	return b
}

func countBills(t *testing.T, db *gorm.DB, supplyID int) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&models.SettleBill{}).Where("supply_id = ?", supplyID).Count(&n).Error; err != nil {
		t.Fatalf("count bills of batch %d: %v", supplyID, err)
	}
	return n
}

// yesterdayOf answers the bill day a freeze at now dates its bills with.
func yesterdayOf(now time.Time) string { return now.AddDate(0, 0, -1).Format("2006-01-02") }

func latestRun(t *testing.T, db *gorm.DB, billDate string) models.SettleRun {
	t.Helper()
	var r models.SettleRun
	if err := db.Where("bill_date = ?", billDate).Order("id DESC").First(&r).Error; err != nil {
		t.Fatalf("read ledger of %s: %v", billDate, err)
	}
	return r
}

// 批次账单链：主表出账水位是节点，一条账单的期初 = 上一次出账的期末；折扣
// 在记账时点冻结——分组折扣 > 面价，总代的通过申请覆盖家族（子供应商的批次
// 无需自己申请）；站点重置读数跌破水位不记账。归属人没有供应商档案的批次、
// 没有渠道的批次都不出账。
func TestFreezeDailyBillsChain(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	// 时间注入：每次冻结推进一天（账单日 = UTC 昨日，一批次一天一条）。
	day := time.Now().UTC()
	defer func(orig func() time.Time) { dailyNow = orig }(dailyNow)
	dailyNow = func() time.Time { return day }
	seedFamilyUser(t, db, 601, "m", 1)
	seedFamilyProfile(t, db, 601, models.LevelMaster)
	seedFamilyUser(t, db, 602, "s", 601)
	seedFamilyProfile(t, db, 602, models.LevelSub)
	seedFamilyUser(t, db, 603, "x", 1)
	tplID := seedBillTemplate(t, db, "tpl-a", 1, 0.5)
	g := templateGroupID(t, db, tplID)
	_, cA := seedBillBatch(t, db, 1, 601, g, "m-a", 100)    // 总代的批次：一条渠道
	_, cB := seedBillBatch(t, db, 2, 602, g, "s-a", 60, 40) // 子供应商的批次：两条渠道
	seedBillBatch(t, db, 3, 603, g, "no-profile", 999)      // 归属人无供应商档案：不记账
	seedBillBatch(t, db, 4, 601, g, "no-channels")          // 没有渠道：不出账

	// 第一轮：两个批次各一条账单（面额 = 增量 × 0.5 单位），折扣随分组 0.5。
	n, err := FreezeDailyBills(ctx, db)
	if err != nil {
		t.Fatalf("freeze: %v", err)
	}
	if n != 2 {
		t.Fatalf("frozen = %d, want 2", n)
	}
	bA := latestBill(t, db, 1)
	if bA.QuotaStart != 0 || bA.QuotaEnd != 100 || bA.FaceUsd != 50 || bA.Rate != 0.5 || bA.PayableUsd != 25 ||
		bA.Status != models.BillUnsettled || bA.BillDate != yesterdayOf(day) || bA.SupplyId != 1 ||
		bA.SupplyLabel != "m-a" || bA.OwnerUserId != 601 || bA.ChannelCount != 1 ||
		bA.GroupId != int64(g) || bA.GroupName == "" || bA.ChannelId != 0 {
		t.Fatalf("bill of batch 1 = %+v, want 0→100 face 50 rate .5 payable 25 (batch grain, frozen labels)", bA)
	}
	bB := latestBill(t, db, 2)
	if bB.QuotaEnd != 100 || bB.ChannelCount != 2 || bB.OwnerUserId != 602 || bB.PayableUsd != 25 {
		t.Fatalf("bill of batch 2 = %+v, want 0→100 (60+40 merged) payable 25", bB)
	}
	if s := batchOf(t, db, 1); s.BilledQuota != 100 || s.BilledAt != day.Unix() {
		t.Fatalf("watermark of batch 1 = %v @%d, want 100 @%d", s.BilledQuota, s.BilledAt, day.Unix())
	}
	if s := batchOf(t, db, 3); s.BilledQuota != 0 {
		t.Fatalf("a batch without a supplier profile must not be billed, watermark = %v", s.BilledQuota)
	}

	// 幂等：同日重跑，台账已完成，直接返回——账单与水位都不动。
	if n, err := FreezeDailyBills(ctx, db); err != nil || n != 0 {
		t.Fatalf("rerun = %d bills err %v, want 0/nil", n, err)
	}
	if got := countBills(t, db, 1); got != 1 {
		t.Fatalf("rerun billed batch 1 again: %d bills", got)
	}

	// ── 禁用与结算解耦（锁语义）────────────────────────────────
	// 批次停用（status=2，主表意图停用、子表渠道由 worker 级联收敛）不是
	// 结算闸门：名下渠道的消耗照常冻结出账，账单照常勾选结账。站点禁用
	// （accept_new=false）在该链路结构性无关——冻结聚合只按 supply_id 读
	// 渠道快照（cached_used_quota），没有站点连接；快照与请求日志的采集也
	// 只跳过连接故障（Reason）的站点，不看 accept_new。
	day = day.AddDate(0, 0, 1)
	off := models.Supply{Id: 21, OwnerUserId: 601, AdminId: createByOf(t, db, 601),
		Label: "off-batch", Type: 1, GroupID: g, Status: 2}
	if err := db.Create(&off).Error; err != nil {
		t.Fatalf("seed disabled batch: %v", err)
	}
	offQuota := 80.0
	if err := db.Create(&models.Channel{Id: 30001, OwnerUserId: 601, AdminId: off.AdminId,
		SupplyId: &off.Id, CachedUsedQuota: &offQuota}).Error; err != nil {
		t.Fatalf("seed channel of disabled batch: %v", err)
	}
	if n, err := FreezeDailyBills(ctx, db); err != nil || n != 1 {
		t.Fatalf("disabled batch freeze = %d bills err %v, want 1/nil", n, err)
	}
	bOff := latestBill(t, db, 21)
	if bOff.QuotaStart != 0 || bOff.QuotaEnd != 80 || bOff.FaceUsd != 40 || bOff.Rate != 0.5 ||
		bOff.Status != models.BillUnsettled {
		t.Fatalf("bill of disabled batch = %+v, want 0→80 face 40 (rate .5) unsettled", bOff)
	}
	// 结账动作同样不问批次状态：勾选账单登记流水，账单翻已结算。
	eOff := &Suppliers{}
	eOff.Orm = db
	offCaller := channels.Caller{UserID: 1, Username: "admin", AllData: true}
	if err := eOff.RecordSettlement(ctx, offCaller, dto.SettlementReq{Id: 601, AmountUsd: 40,
		BillIds: []int{bOff.Id}}, 1, "admin"); err != nil {
		t.Fatalf("settle the disabled batch's bill: %v", err)
	}
	if got := latestBill(t, db, 21); got.Status != models.BillSettled || got.SettlementId == 0 {
		t.Fatalf("settled bill of disabled batch = %+v, want settled with settlement link", got)
	}

	// 增量链（次日）：快照涨到 160 → 新账单 100→160，窗口接上一条的期末。
	day = day.AddDate(0, 0, 1)
	setChannelQuota(t, db, cA[0], 160)
	if n, err := FreezeDailyBills(ctx, db); err != nil || n != 1 {
		t.Fatalf("grow = %d bills err %v, want 1/nil", n, err)
	}
	if b := latestBill(t, db, 1); b.QuotaStart != 100 || b.QuotaEnd != 160 || b.PayableUsd != 15 ||
		b.WindowStart != bA.WindowEnd {
		t.Fatalf("chain bill = %+v, want 100→160 payable 15, window from the previous end", b)
	}

	// 生效折扣（再次日）：通过的特殊折扣申请（0.2，按分组）覆盖分组折扣——只影响新账单。
	if err := db.Create(&models.RateApply{ChannelGroupId: g, OwnerUserId: 601, Rate: 0.2,
		Status: models.RateApplyApproved}).Error; err != nil {
		t.Fatalf("seed apply: %v", err)
	}
	day = day.AddDate(0, 0, 1)
	setChannelQuota(t, db, cA[0], 200)
	if n, err := FreezeDailyBills(ctx, db); err != nil || n != 1 {
		t.Fatalf("special rate = %d bills err %v, want 1/nil", n, err)
	}
	if b := latestBill(t, db, 1); b.QuotaStart != 160 || b.Rate != 0.2 || b.PayableUsd != 4 {
		t.Fatalf("special bill = %+v, want 160→200 rate .2 payable 4", b)
	}

	// 家族折扣（第四天）：子供应商的批次按总代的申请计价——批次合计是两条
	// 渠道之和（60+40 → 70+50）。
	day = day.AddDate(0, 0, 1)
	setChannelQuota(t, db, cB[0], 70)
	setChannelQuota(t, db, cB[1], 50)
	if n, err := FreezeDailyBills(ctx, db); err != nil || n != 1 {
		t.Fatalf("family rate = %d bills err %v, want 1/nil", n, err)
	}
	if b := latestBill(t, db, 2); b.QuotaStart != 100 || b.QuotaEnd != 120 || b.Rate != 0.2 || b.PayableUsd != 2 {
		t.Fatalf("sub family bill = %+v, want 100→120 rate .2 payable 2 (master's apply)", b)
	}

	// 站点重置（第五天）：读数跌破水位不记账（水位保持，涨回后再计费）。
	day = day.AddDate(0, 0, 1)
	setChannelQuota(t, db, cA[0], 50)
	if n, err := FreezeDailyBills(ctx, db); err != nil || n != 0 {
		t.Fatalf("reset = %d bills err %v, want 0/nil", n, err)
	}
	if s := batchOf(t, db, 1); s.BilledQuota != 200 {
		t.Fatalf("a reset moved the watermark: %v, want 200", s.BilledQuota)
	}
	if r := latestRun(t, db, yesterdayOf(day)); r.Status != models.RunDone || r.BelowNode != 1 {
		t.Fatalf("ledger = %+v, want done with one batch below its watermark", r)
	}

	// 三数：已用 = 家族快照合计（50 + 70 + 50 + 停用批次的 80）× 单位；停用
	// 批次的账单已结（40），其余待结 = 85——停用不减对账面。
	var rec dto.OwnSettlements
	if err := reconciliationOf(ctx, db, 601, &rec); err != nil {
		t.Fatalf("reconciliation: %v", err)
	}
	if rec.UsedUsd != (50+70+50+80)*0.5 || rec.SettledUsd != 40 || rec.PendingUsd != 85 {
		t.Fatalf("reconciliation = used %v settled %v pending %v, want 125/40/85", rec.UsedUsd, rec.SettledUsd, rec.PendingUsd)
	}
}

// 出账台账：按账单日唯一，一天一轮。写入者中途死亡的残行从游标续跑（游标
// 之前的批次不再碰）；running 行即使心跳还新鲜也立即接管——租约证明旧写
// 者已死，重启不等到龄；失败的台账从断点重试；主站点单位未知时报错且不建
// 台账。
func TestFreezeDailyBillsLedger(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	day := time.Now().UTC()
	defer func(orig func() time.Time) { dailyNow = orig }(dailyNow)
	dailyNow = func() time.Time { return day }
	seedFamilyUser(t, db, 611, "l", 1)
	seedFamilyProfile(t, db, 611, models.LevelSupplier)
	seedBillBatch(t, db, 1, 611, 0, "a", 10)
	seedBillBatch(t, db, 2, 611, 0, "b", 20)
	seedBillBatch(t, db, 3, 611, 0, "c", 30)

	// 残行：停在游标 2 的 running 台账，心跳停在一小时前。
	stale := models.SettleRun{BillDate: yesterdayOf(day), Status: models.RunRunning, CursorId: 2,
		Scanned: 2, Attempts: 1, StartedAt: day.Unix() - 3600, HeartbeatAt: day.Unix() - 3600}
	if err := db.Create(&stale).Error; err != nil {
		t.Fatalf("seed stale ledger: %v", err)
	}
	n, err := FreezeDailyBills(ctx, db)
	if err != nil || n != 1 {
		t.Fatalf("resume = %d bills err %v, want 1 (only the batch past the cursor)", n, err)
	}
	if batchOf(t, db, 1).BilledQuota != 0 || batchOf(t, db, 2).BilledQuota != 0 || batchOf(t, db, 3).BilledQuota != 30 {
		t.Fatalf("resume billed before the cursor: watermarks %v/%v/%v, want 0/0/30",
			batchOf(t, db, 1).BilledQuota, batchOf(t, db, 2).BilledQuota, batchOf(t, db, 3).BilledQuota)
	}
	if r := latestRun(t, db, yesterdayOf(day)); r.Status != models.RunDone || r.Attempts != 2 ||
		r.CursorId != 3 || r.Created != 1 || r.Scanned != 3 {
		t.Fatalf("resumed ledger = %+v, want done attempts 2 cursor 3 created 1 scanned 3", r)
	}

	// 有人在做：running 台账即使心跳还新鲜也立即接管（租约证明旧写者已死），
	// 从游标续跑——已出过账的批次 3 不重出，缺的批次 1、2 补上。
	day = day.AddDate(0, 0, 1)
	busy := models.SettleRun{BillDate: yesterdayOf(day), Status: models.RunRunning, Attempts: 1,
		StartedAt: day.Unix(), HeartbeatAt: day.Unix()}
	if err := db.Create(&busy).Error; err != nil {
		t.Fatalf("seed busy ledger: %v", err)
	}
	if n, err := FreezeDailyBills(ctx, db); err != nil || n != 2 {
		t.Fatalf("takeover = %d bills err %v, want 2 (batches 1 and 2; batch 3 stays billed)", n, err)
	}
	if r := latestRun(t, db, yesterdayOf(day)); r.Status != models.RunDone || r.Attempts != 2 ||
		r.CursorId != 3 || r.Created != 2 {
		t.Fatalf("taken-over ledger = %+v, want done attempts 2 cursor 3 created 2", r)
	}
	if batchOf(t, db, 1).BilledQuota != 10 || batchOf(t, db, 2).BilledQuota != 20 || batchOf(t, db, 3).BilledQuota != 30 {
		t.Fatalf("watermarks after the takeover = %v/%v/%v, want 10/20/30",
			batchOf(t, db, 1).BilledQuota, batchOf(t, db, 2).BilledQuota, batchOf(t, db, 3).BilledQuota)
	}

	// 失败的台账：从断点重试。新批次 4 是这台账欠的唯一增量。
	day = day.AddDate(0, 0, 1)
	seedBillBatch(t, db, 4, 611, 0, "d", 40)
	failed := models.SettleRun{BillDate: yesterdayOf(day), Status: models.RunFailed, Attempts: 1,
		StartedAt: day.Unix(), FinishedAt: day.Unix(), Error: "主站点额度单位未知"}
	if err := db.Create(&failed).Error; err != nil {
		t.Fatalf("seed failed ledger: %v", err)
	}
	if n, err := FreezeDailyBills(ctx, db); err != nil || n != 1 {
		t.Fatalf("retry = %d bills err %v, want 1/nil", n, err)
	}
	if r := latestRun(t, db, yesterdayOf(day)); r.Status != models.RunDone || r.Attempts != 2 || r.Error != "" {
		t.Fatalf("retried ledger = %+v, want done attempts 2 no error", r)
	}

	// 主站点单位未知：报错、不建台账（下一个重试周期再来）。
	day = day.AddDate(0, 0, 1)
	old := homeUnitOverride
	homeUnitOverride = 0
	_, err = FreezeDailyBills(ctx, db)
	homeUnitOverride = old
	if err == nil {
		t.Fatal("an unknown home unit must fail the round")
	}
	var runs int64
	db.Model(&models.SettleRun{}).Where("bill_date = ?", yesterdayOf(day)).Count(&runs)
	if runs != 0 {
		t.Fatalf("a failed-to-start round left a ledger row: %d", runs)
	}
}

// 水位推进是带比较的：存储的水位不等于账单的期初读数就一行不动（别处已
// 推进过），整块回滚；对上才推进并记下出账时刻。
func TestAdvanceWatermarksCompareAndSet(t *testing.T) {
	db := familyDB(t)
	batch := models.Supply{OwnerUserId: 1, Label: "cas"}
	if err := db.Create(&batch).Error; err != nil {
		t.Fatalf("seed batch: %v", err)
	}
	if err := db.Exec("UPDATE nasub_supply SET billed_quota = 120 WHERE id = ?", batch.Id).Error; err != nil {
		t.Fatalf("move the watermark: %v", err)
	}
	row := models.SettleBill{SupplyId: batch.Id, QuotaStart: 100, QuotaEnd: 160}
	if err := advanceWatermarks(db, []models.SettleBill{row}, 1700000000); !errors.Is(err, errBillConflict) {
		t.Fatalf("a moved watermark advanced: %v, want errBillConflict", err)
	}
	if s := batchOf(t, db, batch.Id); s.BilledQuota != 120 || s.BilledAt != 0 {
		t.Fatalf("a conflicting advance wrote: %v @%d, want 120 @0", s.BilledQuota, s.BilledAt)
	}
	row.QuotaStart = 120
	if err := advanceWatermarks(db, []models.SettleBill{row}, 1700000000); err != nil {
		t.Fatalf("a matching advance: %v", err)
	}
	if s := batchOf(t, db, batch.Id); s.BilledQuota != 160 || s.BilledAt != 1700000000 {
		t.Fatalf("advance = %v @%d, want 160 @1700000000", s.BilledQuota, s.BilledAt)
	}
}

// 上一轮中断前提交的分块已经给批次出过当天的账：重跑时先查重，它被跳过，
// 不重复出账。
func TestFreezeDailyBillsSkipsBilledDay(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	seedFamilyUser(t, db, 621, "d", 1)
	seedFamilyProfile(t, db, 621, models.LevelSupplier)
	seedBillBatch(t, db, 1, 621, 0, "a", 10)
	seedBillBatch(t, db, 2, 621, 0, "b", 20)
	if err := db.Create(&models.SettleBill{OwnerUserId: 621, SupplyId: 2, SupplyLabel: "b",
		BillDate: yesterdayOf(dailyNow()), QuotaEnd: 20, FaceUsd: 10, PayableUsd: 10,
		Status: models.BillUnsettled}).Error; err != nil {
		t.Fatalf("seed the earlier chunk's bill: %v", err)
	}
	n, err := FreezeDailyBills(ctx, db)
	if err != nil || n != 1 {
		t.Fatalf("freeze = %d bills err %v, want 1 (the billed batch is skipped)", n, err)
	}
	if got := countBills(t, db, 2); got != 1 {
		t.Fatalf("bills of batch 2 = %d, want 1", got)
	}
	if batchOf(t, db, 1).BilledQuota != 10 {
		t.Fatalf("batch 1 was not billed: %v", batchOf(t, db, 1).BilledQuota)
	}
}

// 结算：弹窗列的是家族的未结算批次账单（按标识/渠道分组筛）；登记结账全有
// 或全无——勾选里混进别家的账单或不存在的 id 整笔拒绝；本笔的消耗与面额由
// 服务端从账单冻结值算出；流水可回放到批次账单，存量渠道口径的账单也照常。
func TestBillSettlementFlow(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	seedFamilyUser(t, db, 701, "m", 1)
	seedFamilyProfile(t, db, 701, models.LevelMaster)
	seedFamilyUser(t, db, 702, "s", 701)
	seedFamilyProfile(t, db, 702, models.LevelSub)
	seedFamilyUser(t, db, 703, "o", 1)
	seedFamilyProfile(t, db, 703, models.LevelSupplier)
	tplID := seedBillTemplate(t, db, "tpl-b", 1, 0.5)
	g := templateGroupID(t, db, tplID)
	_, cM := seedBillBatch(t, db, 1, 701, g, "m-b", 100) // 面额 50 / 应付 25
	seedBillBatch(t, db, 2, 702, g, "s-b", 40)           // 面额 20 / 应付 10（家族，归结到总代）
	seedBillBatch(t, db, 3, 703, g, "o-b", 10)           // 别人家的账单
	if _, err := FreezeDailyBills(ctx, db); err != nil {
		t.Fatalf("freeze: %v", err)
	}
	bM, bS, bO := latestBill(t, db, 1).Id, latestBill(t, db, 2).Id, latestBill(t, db, 3).Id

	e := &Suppliers{}
	e.Orm = db
	allData := channels.Caller{UserID: 1, Username: "admin", AllData: true}

	out := dto.SettleBillsResp{}
	q := dto.SettleItemsReq{}
	q.PageIndex, q.PageSize = 1, 10
	if err := e.SettleItems(ctx, allData, 701, q, &out); err != nil {
		t.Fatalf("settle items: %v", err)
	}
	if out.Count != 2 || out.FaceTotal != 70 || out.PayableTotal != 35 || len(out.Bills) != 2 {
		t.Fatalf("items = count %d face %v payable %v rows %d, want 2/70/35/2",
			out.Count, out.FaceTotal, out.PayableTotal, len(out.Bills))
	}
	if r := out.Bills[0]; r.SupplyId != 1 || r.Label != "m-b" ||
		r.GroupId != int64(g) || r.Group == "" || r.FaceUsd != 50 || r.PayableUsd != 25 {
		t.Fatalf("dialog row = %+v, want batch 1 (m-b, face 50 payable 25)", r)
	}
	// 筛选：标识模糊命中子供应商的批次；换一个分组则空。
	q.Label = "s-"
	if err := e.SettleItems(ctx, allData, 701, q, &out); err != nil || out.Count != 1 || out.Bills[0].SupplyId != 2 {
		t.Fatalf("filter by label = count %d err %v, want the sub's batch", out.Count, err)
	}
	q.Label, q.GroupId = "", int64(g)+1
	if err := e.SettleItems(ctx, allData, 701, q, &out); err != nil || out.Count != 0 {
		t.Fatalf("filter by another group = count %d err %v, want none", out.Count, err)
	}

	// 全有或全无：混进别家的账单、不存在的 id——整笔拒绝，账单与流水原地不动。
	var before int64
	db.Model(&models.Settlement{}).Count(&before)
	for _, bad := range [][]int{{bM, bO}, {bM, 999999}} {
		if err := e.RecordSettlement(ctx, allData, dto.SettlementReq{Id: 701, AmountUsd: 50, BillIds: bad}, 1, "admin"); err == nil {
			t.Fatalf("bills %v must be rejected whole", bad)
		}
	}
	var after int64
	db.Model(&models.Settlement{}).Count(&after)
	if after != before {
		t.Fatalf("a rejected settlement left %d payment rows", after-before)
	}
	if b := latestBill(t, db, 1); b.Status != models.BillUnsettled {
		t.Fatalf("a rejected settlement moved a bill: %+v", b)
	}

	// 对总代结算家族账单：消耗/面额由服务端从账单的冻结值算出，两张账单置为
	// 已结算并指向流水。
	if err := e.RecordSettlement(ctx, allData, dto.SettlementReq{Id: 701, AmountUsd: 30, ExchangeRate: 6.7,
		BillIds: []int{bM, bS}}, 1, "admin"); err != nil {
		t.Fatalf("settle family: %v", err)
	}
	for _, id := range []int{bM, bS} {
		var b models.SettleBill
		db.Where("id = ?", id).First(&b)
		if b.Status != models.BillSettled || b.SettlementId == 0 || b.SettledAt == nil {
			t.Fatalf("bill %d after settle = %+v, want settled with settlement link", id, b)
		}
	}
	var st models.Settlement
	db.Where("user_id = ?", 701).Order("id DESC").First(&st)
	if st.AmountUsd != 30 || st.UsedUsd != 70 || st.SettleUsd != 35 || st.ExchangeRate != 6.7 {
		t.Fatalf("payment = %+v, want amount 30 used 70 (face sum) settle 35 (payable sum)", st)
	}
	// 重复结算同一批账单：拒绝。
	if err := e.RecordSettlement(ctx, allData, dto.SettlementReq{Id: 701, AmountUsd: 30, BillIds: []int{bM, bS}}, 1, "admin"); err == nil {
		t.Fatal("settling settled bills must be rejected")
	}

	// 三数：家族待结清零，已结 = 已结算账单的面额合计（70）。
	var rec dto.OwnSettlements
	if err := reconciliationOf(ctx, db, 701, &rec); err != nil {
		t.Fatalf("reconciliation: %v", err)
	}
	if rec.UsedUsd != 70 || rec.SettledUsd != 70 || rec.PendingUsd != 0 {
		t.Fatalf("reconciliation = used %v settled %v pending %v, want 70/70/0", rec.UsedUsd, rec.SettledUsd, rec.PendingUsd)
	}

	// 流水回放：两条批次口径的明细；存量渠道口径的账单（经渠道回链）照常回放。
	trail := itemsBySettlement(ctx, db, []int{st.Id})
	if len(trail[st.Id]) != 2 || trail[st.Id][0].Kind != "supply" || trail[st.Id][0].SupplyId != 1 ||
		trail[st.Id][1].SupplyId != 2 || trail[st.Id][0].Name != "m-b" {
		t.Fatalf("trail = %+v, want two supply lines (batches 1 and 2)", trail[st.Id])
	}
	now := time.Now().Unix()
	if err := db.Create(&models.SettleBill{OwnerUserId: 701, ChannelId: cM[0], ChannelName: "old-ch",
		BillDate: "2020-01-01", FaceUsd: 1, Rate: 1, PayableUsd: 1, WindowEnd: now,
		Status: models.BillSettled, SettlementId: st.Id}).Error; err != nil {
		t.Fatalf("seed a legacy channel bill: %v", err)
	}
	trail = itemsBySettlement(ctx, db, []int{st.Id})
	if len(trail[st.Id]) != 3 || trail[st.Id][2].Kind != "channel" || trail[st.Id][2].ChannelId != cM[0] {
		t.Fatalf("trail = %+v, want the legacy channel bill as a third line", trail[st.Id])
	}

	// 已结转的旧行（口径切换时并进了期初批次账单）不进对账单：它的金额已经
	// 在期初账单里，再算一遍是重复计数。
	if err := db.Create(&models.SettleBill{OwnerUserId: 701, ChannelId: cM[0], ChannelName: "old-rolled",
		BillDate: "2020-01-02", FaceUsd: 99, Rate: 1, PayableUsd: 99, WindowEnd: now,
		Status: models.BillRolled, RolledTo: bM}).Error; err != nil {
		t.Fatalf("seed a rolled legacy line: %v", err)
	}

	// 对账单（家族口径）：期间批次消耗两行——子供应商的账单在内，旧口径账单
	// 经渠道回链归到批次 1，已结转的行不计。
	stOut := dto.Statement{}
	if err := e.Statement(ctx, allData, 701, now-3600, now+3600, &stOut); err != nil {
		t.Fatalf("statement: %v", err)
	}
	if len(stOut.Supplies) != 2 || stOut.PeriodUsedUsd != 71 || stOut.PeriodPayableUsd != 36 {
		t.Fatalf("statement = %d batches used %v payable %v, want 2/71/36", len(stOut.Supplies), stOut.PeriodUsedUsd, stOut.PeriodPayableUsd)
	}
	if r := stOut.Supplies[0]; r.SupplyId != 1 || r.Label != "m-b" || r.Type != 1 || r.Bills != 2 || r.UsedUsd != 51 {
		t.Fatalf("statement line = %+v, want batch 1 (m-b) with two bills face 51", r)
	}

	// 从子供应商行登记（无账单的手工行）：流水落到其总代 701 名下——家族
	// 同一本账；子行打开的结账记录读的也是这本账（总代的两笔流水）。
	if err := e.RecordSettlement(ctx, allData, dto.SettlementReq{Id: 702, AmountUsd: 1, Note: "子行手工"}, 1, "admin"); err != nil {
		t.Fatalf("settling from the sub's row: %v", err)
	}
	var subLedger struct {
		UserId    int
		AmountUsd float64
	}
	db.Model(&models.Settlement{}).Select("user_id, amount_usd").Order("id DESC").Limit(1).Scan(&subLedger)
	if subLedger.UserId != 701 || subLedger.AmountUsd != 1 {
		t.Fatalf("sub-row settlement = user %d amount %v, want user 701 amount 1", subLedger.UserId, subLedger.AmountUsd)
	}
	var subRows []dto.SettlementRow
	var subCnt int64
	if _, err := e.ListSettlements(ctx, allData, 702, dto.SettlementsGetPageReq{}, &subRows, &subCnt); err != nil {
		t.Fatalf("sub payments: %v", err)
	}
	if subCnt != 2 {
		t.Fatalf("sub payments count = %d, want the master's 2 rows", subCnt)
	}
}

func TestRateApplyFlow(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	seedFamilyRole(t, db, "nasub_portal")
	seedFamilyUser(t, db, 802, "m", 1) // 总代：801 的 create_by，家族折扣来源
	seedFamilyUser(t, db, 801, "s", 802)
	seedFamilyProfile(t, db, 801, models.LevelSupplier)
	tplID := seedBillTemplate(t, db, "tpl-c", 1, 1)
	tplID2 := seedBillTemplate(t, db, "tpl-c2", 3, 1)
	seedBillChannel(t, db, 31, 801, &tplID, 0)
	seedBillChannel(t, db, 32, 801, &tplID2, 0)
	g1 := templateGroupID(t, db, tplID)
	g3 := templateGroupID(t, db, tplID2)

	s := &RateApplies{}
	s.Orm = db
	// 非供应商拒绝。
	if _, _, err := s.Create(ctx, 999, "x", dto.RateApplyCreateReq{ChannelGroupId: g1, Rate: 0.5}); err == nil {
		t.Fatal("non-supplier applying must be rejected")
	}
	// 折扣越界拒绝。
	if _, _, err := s.Create(ctx, 801, "s", dto.RateApplyCreateReq{ChannelGroupId: g1, Rate: 0}); err == nil {
		t.Fatal("rate 0 must be rejected")
	}
	// 分组不存在拒绝。
	if _, _, err := s.Create(ctx, 801, "s", dto.RateApplyCreateReq{ChannelGroupId: 99999, Rate: 0.5}); err == nil {
		t.Fatal("unknown group must be rejected")
	}
	// 停用的分组拒绝（停用组视同未分组，无处计价）。
	disabled := models.ChannelGroup{Name: "seed-g-disabled", ChannelType: 3, SettleRate: 1, Models: "m", Enabled: false}
	if err := db.Create(&disabled).Error; err != nil {
		t.Fatalf("seed disabled group: %v", err)
	}
	if _, _, err := s.Create(ctx, 801, "s", dto.RateApplyCreateReq{ChannelGroupId: disabled.Id, Rate: 0.5}); err == nil {
		t.Fatal("disabled group must be rejected")
	}
	// 渠道没绑定该分组也放行（申请与渠道解耦）：启用分组即可申请，通过后
	// 名下绑定该分组的渠道才实际计价——现在没有就是暂不生效。
	unbound := models.ChannelGroup{Name: "seed-g-unbound", ChannelType: 1, SettleRate: 1, Models: "m", Enabled: true}
	if err := db.Create(&unbound).Error; err != nil {
		t.Fatalf("seed unbound group: %v", err)
	}
	if _, _, err := s.Create(ctx, 801, "s", dto.RateApplyCreateReq{ChannelGroupId: unbound.Id, Rate: 0.5}); err != nil {
		t.Fatalf("apply on a group without bound channels must pass: %v", err)
	}
	// 不同分组各自独立待审批。
	otherGroupApplyID, voided, err := s.Create(ctx, 801, "s", dto.RateApplyCreateReq{ChannelGroupId: g3, Rate: 0.7})
	if err != nil || voided != 0 {
		t.Fatalf("create group3: id=%d voided=%d err=%v", otherGroupApplyID, voided, err)
	}
	// 同分组多次提交：旧的待审批自动作废，只保留最新一条待审核。
	idOld1, voided, err := s.Create(ctx, 801, "s", dto.RateApplyCreateReq{ChannelGroupId: g1, Rate: 0.3, Reason: "第一次申请"})
	if err != nil || voided != 0 {
		t.Fatalf("create 1st: id=%d voided=%d err=%v", idOld1, voided, err)
	}
	idOld2, voided, err := s.Create(ctx, 801, "s", dto.RateApplyCreateReq{ChannelGroupId: g1, Rate: 0.35, Reason: "改一下"})
	if err != nil || voided != 1 {
		t.Fatalf("create 2nd (supersede 1st): id=%d voided=%d err=%v", idOld2, voided, err)
	}
	id, voided, err := s.Create(ctx, 801, "s", dto.RateApplyCreateReq{ChannelGroupId: g1, Rate: 0.4, Reason: "最终版"})
	if err != nil || voided != 1 {
		t.Fatalf("create 3rd (supersede 2nd): id=%d voided=%d err=%v", id, voided, err)
	}
	var old1, old2, latest, group3Row models.RateApply
	db.First(&old1, idOld1)
	db.First(&old2, idOld2)
	db.First(&latest, id)
	db.First(&group3Row, otherGroupApplyID)
	if old1.Status != models.RateApplyVoided || old2.Status != models.RateApplyVoided {
		t.Fatalf("previous pending applies must be voided: old1=%d old2=%d", old1.Status, old2.Status)
	}
	if latest.Status != models.RateApplyPending {
		t.Fatalf("latest apply must stay pending: %d", latest.Status)
	}
	if group3Row.Status != models.RateApplyPending {
		t.Fatalf("other group pending apply must not be voided: %d", group3Row.Status)
	}
	// 已作废的申请不可审批。
	if err := s.Review(ctx, idOld1, true, "", 1, "admin"); err == nil {
		t.Fatal("reviewing a voided apply must be rejected")
	}
	// 审批最新一条：通过后不可重复处理。
	if err := s.Review(ctx, id, true, "", 1, "admin"); err != nil {
		t.Fatalf("approve: %v", err)
	}
	var row models.RateApply
	db.First(&row, id)
	if row.Status != models.RateApplyApproved || row.ReviewedBy != 1 || row.ReviewedAt == nil {
		t.Fatalf("approved row = %+v", row)
	}
	if err := s.Review(ctx, id, false, "", 1, "admin"); err == nil {
		t.Fatal("re-reviewing must be rejected")
	}
	// 生效折扣解析：最新通过的申请覆盖旧申请与分组折扣；新申请不作废已通过的历史记录。
	id2, voided, err := s.Create(ctx, 801, "s", dto.RateApplyCreateReq{ChannelGroupId: g1, Rate: 0.6})
	if err != nil || voided != 0 {
		t.Fatalf("create after approved: id=%d voided=%d err=%v", id2, voided, err)
	}
	db.First(&row, id)
	if row.Status != models.RateApplyApproved {
		t.Fatalf("already approved apply must stay approved, got %d", row.Status)
	}
	if err := s.Review(ctx, id2, true, "", 1, "admin"); err != nil {
		t.Fatalf("approve 2nd: %v", err)
	}
	ms, err := channels.Mappings(ctx, db, channels.Filter{ChannelID: 31})
	if err != nil {
		t.Fatalf("mappings: %v", err)
	}
	rates := channels.EffectiveRates(ctx, db, ms)
	if rates[31] != 0.6 {
		t.Fatalf("effective rate = %v, want 0.6 (latest approved wins)", rates[31])
	}
	// 我的申请列表：按状态筛选已作废 + 全部列表带生效折扣。
	voidedList := make([]dto.RateApplyView, 0)
	var voidedCount int64
	vq := dto.OwnRateAppliesGetPageReq{Status: models.RateApplyVoided}
	vq.PageIndex, vq.PageSize = 1, 10
	if err := s.Own(ctx, 801, vq, &voidedList, &voidedCount); err != nil {
		t.Fatalf("own voided list: %v", err)
	}
	if voidedCount != 2 || len(voidedList) != 2 {
		t.Fatalf("own voided rows = %d/%d, want 2/2", voidedCount, len(voidedList))
	}
	own := make([]dto.RateApplyView, 0)
	var count int64
	oq := dto.OwnRateAppliesGetPageReq{}
	oq.PageIndex, oq.PageSize = 1, 10
	if err := s.Own(ctx, 801, oq, &own, &count); err != nil {
		t.Fatalf("own list: %v", err)
	}
	if count != 6 || len(own) != 6 {
		t.Fatalf("own rows = %d/%d, want 6/6 (incl. the unbound-group apply)", count, len(own))
	}
	for _, r := range own {
		if r.ChannelGroupId == g1 && r.EffectiveRate != 0.6 {
			t.Fatalf("own row = %+v, want effective 0.6 on group %d", r, g1)
		}
	}
	// 总代家族折扣：总代（802，801 的 create_by）在 g3 的通过申请覆盖分组折扣。
	db.Create(&models.RateApply{ChannelGroupId: g3, OwnerUserId: 802, Rate: 0.9, Status: models.RateApplyApproved})
	// admin 全量列表：生效折扣同一条规则——自己的最新通过（g1 = 0.6）>
	// 总代家族（g3 = 0.9）> 分组折扣 > 1，审批时按现价参考。
	adm := make([]dto.RateApplyView, 0)
	var admCount int64
	aq := dto.RateAppliesGetPageReq{}
	aq.PageIndex, aq.PageSize = 1, 10
	if err := s.List(ctx, channels.Caller{UserID: 1, Username: "admin", AllData: true}, aq, &adm, &admCount); err != nil {
		t.Fatalf("admin list: %v", err)
	}
	if admCount != 7 || len(adm) != 7 {
		t.Fatalf("admin rows = %d/%d, want 7/7 (incl. the unbound-group apply)", admCount, len(adm))
	}
	for _, r := range adm {
		if r.ChannelGroupId == g1 && r.EffectiveRate != 0.6 {
			t.Fatalf("admin row = %+v, want effective 0.6 on group %d", r, g1)
		}
		if r.ChannelGroupId == g3 && r.EffectiveRate != 0.9 {
			t.Fatalf("admin row = %+v, want family effective 0.9 on group %d", r, g3)
		}
	}
}

func TestMasterScopeCoversFamilyChannels(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	seedFamilyUser(t, db, 901, "m", 1)
	seedFamilyProfile(t, db, 901, models.LevelMaster)
	seedFamilyUser(t, db, 902, "s", 901)
	seedFamilyProfile(t, db, 902, models.LevelSub)
	seedBillChannel(t, db, 41, 901, nil, 10)
	seedBillChannel(t, db, 42, 902, nil, 20)

	// 总代的视野 = 家族渠道（自己 + 名下子供应商）。
	master := channels.Caller{UserID: 901, Supplier: true, Level: models.LevelMaster,
		FamilyUserIDs: familyUserIDs(ctx, db, 901)}
	ms, err := channels.Mappings(ctx, db, master.Scope())
	if err != nil {
		t.Fatalf("master mappings: %v", err)
	}
	ids := map[int]bool{}
	for _, m := range ms {
		ids[m.ChannelID] = true
	}
	if !ids[41] || !ids[42] {
		t.Fatalf("master scope = %v, want both family channels", ids)
	}

	// 普通供应商与子供应商只看自己的。
	plain := channels.Caller{UserID: 902, Supplier: true, Level: models.LevelSub,
		FamilyUserIDs: familyUserIDs(ctx, db, 902)}
	ms, err = channels.Mappings(ctx, db, plain.Scope())
	if err != nil {
		t.Fatalf("sub mappings: %v", err)
	}
	if len(ms) != 1 || ms[0].ChannelID != 42 {
		t.Fatalf("sub scope = %v, want only its own channel", ms)
	}
}

// 批次的渠道当天消费后被软删除，出账仍须计入它的消耗（批次合计含软删渠道，
// 与对账页的口径一致）。
func TestFreezeDailyBillsIncludesSoftDeletedChannels(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	seedFamilyUser(t, db, 701, "sup-del", 1)
	seedFamilyProfile(t, db, 701, models.LevelSupplier)
	tplID := seedBillTemplate(t, db, "tpl-del", 1, 0.8)
	_, c := seedBillBatch(t, db, 1, 701, templateGroupID(t, db, tplID), "del", 200)
	if err := channels.SoftDeleteChannel(ctx, db, c[0], 1); err != nil {
		t.Fatalf("soft delete: %v", err)
	}

	n, err := FreezeDailyBills(ctx, db)
	if err != nil {
		t.Fatalf("freeze: %v", err)
	}
	if n != 1 {
		t.Fatalf("frozen = %d, want 1 (a soft-deleted channel's spend must be billed)", n)
	}
	if b := latestBill(t, db, 1); b.QuotaEnd != 200 || b.ChannelCount != 1 || b.FaceUsd != 100 || b.PayableUsd != 80 {
		t.Fatalf("bill = %+v, want quota_end 200 face 100 payable 80", b)
	}
}

// 工作台折扣信息（启用分组一行一条，与名下渠道无关）：行集 = 启用分组
// 全集，生效折扣按「自己最新通过 > 总代家族 > 分组折扣」解析，待审批不
// 打折；停用分组不列（视同未分组）。
func TestOwnGroupsDiscountView(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	if err := db.AutoMigrate(&models.Pool{}); err != nil {
		t.Fatalf("migrate pool: %v", err)
	}
	seedFamilyRole(t, db, "nasub_portal")
	seedFamilyUser(t, db, 901, "m", 1)
	seedFamilyProfile(t, db, 901, models.LevelMaster)
	seedFamilyUser(t, db, 902, "s", 901)
	seedFamilyProfile(t, db, 902, models.LevelSub)
	for _, p := range []models.Pool{{Name: "pool-a", BaseUrl: "https://a"}, {Name: "pool-b", BaseUrl: "https://b"}} {
		if err := db.Create(&p).Error; err != nil {
			t.Fatalf("seed pool %s: %v", p.Name, err)
		}
	}
	// 三个类型各自的分组折扣：1→0.8、3→1、14→0.9（类型 A/B/C 各一个模板）。
	tplA := seedBillTemplate(t, db, "tpl-alpha", 1, 0.8)
	tplB := seedBillTemplate(t, db, "tpl-beta", 3, 1)
	tplC := seedBillTemplate(t, db, "tpl-gamma", 14, 0.9)
	gA := templateGroupID(t, db, tplA)
	gB := templateGroupID(t, db, tplB)
	gC := templateGroupID(t, db, tplC)
	db.Model(&models.Template{}).Where("id IN ?", []int{tplA, tplC}).Update("pool_id", 1) // pool-a
	db.Model(&models.Template{}).Where("id = ?", tplB).Update("pool_id", 2)               // pool-b

	// 渠道与折扣视图无关（行集只由分组表决定）：启用绑定渠道一个不留，只
	// 播停用/软删/未绑模板的渠道——视图仍应列出全部启用分组，任何渠道都
	// 不进（也不挡）折扣视图。
	seed := func(id, want int, tpl *int) {
		t.Helper()
		ch := models.Channel{Id: id, OwnerUserId: 902, AdminId: createByOf(t, db, 902), WantStatus: want, TemplateId: tpl}
		if err := db.Create(&ch).Error; err != nil {
			t.Fatalf("seed channel %d: %v", id, err)
		}
	}
	tplAInt := tplA
	seed(43, 2, &tplAInt) // 停用渠道
	seed(45, 1, &tplAInt)
	db.Delete(&models.Channel{}, 45) // 软删渠道
	seed(46, 1, nil)                 // 无模板渠道

	// 停用分组不进视图：再建一个停用组（过滤口径 = WHERE enabled = 1——
	// 停用组视同未分组，折扣无处申请）。
	if err := db.Create(&models.ChannelGroup{Name: "seed-g-off", ChannelType: 3, SettleRate: 0.4, Models: "m", Enabled: false}).Error; err != nil {
		t.Fatalf("seed disabled group: %v", err)
	}

	s := &RateApplies{}
	s.Orm = db
	// 总代在分组 A 与 C 的家族折扣（0.5）；自己在分组 A 的通过申请（0.6）应盖过它；
	// 自己在分组 B 只有待审批（0.7）——通过前账单仍按分组折扣。
	if err := db.Create(&models.RateApply{ChannelGroupId: gA, OwnerUserId: 901, Rate: 0.5, Status: models.RateApplyApproved}).Error; err != nil {
		t.Fatalf("seed family apply groupA: %v", err)
	}
	if err := db.Create(&models.RateApply{ChannelGroupId: gC, OwnerUserId: 901, Rate: 0.5, Status: models.RateApplyApproved}).Error; err != nil {
		t.Fatalf("seed family apply groupC: %v", err)
	}
	if err := db.Create(&models.RateApply{ChannelGroupId: gA, OwnerUserId: 902, Rate: 0.6, Status: models.RateApplyApproved}).Error; err != nil {
		t.Fatalf("seed own apply groupA: %v", err)
	}
	if err := db.Create(&models.RateApply{ChannelGroupId: gB, OwnerUserId: 902, Rate: 0.7, Status: models.RateApplyPending}).Error; err != nil {
		t.Fatalf("seed own apply groupB: %v", err)
	}

	list := make([]dto.RateApplyGroupRow, 0)
	if err := s.OwnGroups(ctx, 902, &list); err != nil {
		t.Fatalf("own groups: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("rows = %d, want 3 (three enabled groups): %+v", len(list), list)
	}
	// 行序 = group_id 升序（A / B / C）。
	if list[0].GroupId != gA || list[0].RefRate != 0.8 || list[0].Rate != 0.6 || list[0].Pending {
		t.Fatalf("groupA row = %+v, want ref .8 rate .6 no pending (own beats family)", list[0])
	}
	if list[1].GroupId != gB || list[1].Rate != 1 || !list[1].Pending || list[1].PendingRate != 0.7 {
		t.Fatalf("groupB row = %+v, want rate 1 (pending apply does not discount) with pending flag at .7", list[1])
	}
	if list[2].GroupId != gC || list[2].RefRate != 0.9 || list[2].Rate != 0.5 || list[2].Pending {
		t.Fatalf("groupC row = %+v, want ref .9 rate .5 (master family discount covers the sub)", list[2])
	}
}

// 冻结落渠道明细：每张账单同事务写 nasub_settle_bill_channel——期初 = 该渠道
// 上次已记录的期末（首条为 0），只记非零增量，面额定标后一张账单的明细面额
// 之和等于账单面额；静默渠道不落行，跨度由下次账累计。
func TestFreezeDailyBillsChannelDetails(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	day := time.Now().UTC()
	defer func(orig func() time.Time) { dailyNow = orig }(dailyNow)
	dailyNow = func() time.Time { return day }
	seedFamilyUser(t, db, 611, "d", 1)
	seedFamilyProfile(t, db, 611, models.LevelSupplier)
	seedBillTemplate(t, db, "tpl-d", 1, 1)
	_, chs := seedBillBatch(t, db, 10, 611, templateGroupID(t, db, seedBillTemplate(t, db, "tpl-d2", 1, 1)), "d-a", 100, 60)
	for i, id := range chs { // 渠道的推送名与标识：明细行冻结它们
		if err := db.Model(&models.Channel{}).Where("id = ?", id).
			Updates(map[string]any{"label": "d-a", "name": fmt.Sprintf("d-ch-%d", i+1)}).Error; err != nil {
			t.Fatalf("name channel %d: %v", id, err)
		}
	}

	details := func(t *testing.T) []models.SettleBillChannel {
		t.Helper()
		var rows []models.SettleBillChannel
		if err := db.Model(&models.SettleBillChannel{}).Order("channel_id").Find(&rows).Error; err != nil {
			t.Fatalf("read details: %v", err)
		}
		return rows
	}

	// 第一轮：账单 0→160 面额 80，明细两行 0→100 面额 50、0→60 面额 30。
	if n, err := FreezeDailyBills(ctx, db); err != nil || n != 1 {
		t.Fatalf("freeze = %d bills err %v, want 1/nil", n, err)
	}
	b := latestBill(t, db, 10)
	rows := details(t)
	if len(rows) != 2 || rows[0].BillId != b.Id {
		t.Fatalf("detail rows = %+v, want 2 rows of bill %d", rows, b.Id)
	}
	if rows[0].QuotaStart != 0 || rows[0].QuotaEnd != 100 || rows[0].FaceUsd != 50 ||
		rows[1].QuotaStart != 0 || rows[1].QuotaEnd != 60 || rows[1].FaceUsd != 30 {
		t.Fatalf("detail readings = %+v, want 0→100 face 50 and 0→60 face 30", rows)
	}
	if rows[0].ChannelName == "" || rows[0].Label != "d-a" {
		t.Fatalf("detail freeze labels = %+v, want frozen name/label", rows)
	}

	// 次日：渠道 A 涨 80，渠道 B 静默（不落行）——账单 160→240 面额 40，
	// 明细只一行 100→180 面额 40（期初接上次期末，B 的跨度留给下次）。
	day = day.AddDate(0, 0, 1)
	setChannelQuota(t, db, chs[0], 180)
	if n, err := FreezeDailyBills(ctx, db); err != nil || n != 1 {
		t.Fatalf("freeze 2 = %d bills err %v, want 1/nil", n, err)
	}
	b2 := latestBill(t, db, 10)
	rows = details(t)
	if len(rows) != 3 {
		t.Fatalf("detail rows after round 2 = %+v, want 3 (silent channel skipped)", rows)
	}
	var last models.SettleBillChannel
	for _, r := range rows {
		if r.BillId == b2.Id && r.ChannelId == chs[0] {
			last = r
		}
	}
	if last.Id == 0 || last.QuotaStart != 100 || last.QuotaEnd != 180 || last.FaceUsd != 40 {
		t.Fatalf("round-2 detail = %+v, want bill %d channel %d 100→180 face 40", last, b2.Id, chs[0])
	}

	// 定标兜底：抹掉历史明细（模拟升级前的账单没有逐渠道读数），渠道读数
	// 大涨一轮——渠道 delta 合计超出账单增量，面额按比例定标后仍等于账单面额。
	day = day.AddDate(0, 0, 1)
	if err := db.Unscoped().Where("1=1").Delete(&models.SettleBillChannel{}).Error; err != nil { // 硬删：期初查询是 raw SQL，软删行仍可见
		t.Fatalf("clear details: %v", err)
	}
	setChannelQuota(t, db, chs[0], 300)
	setChannelQuota(t, db, chs[1], 80)
	if n, err := FreezeDailyBills(ctx, db); err != nil || n != 1 {
		t.Fatalf("freeze 3 = %d bills err %v, want 1/nil", n, err)
	}
	b3 := latestBill(t, db, 10)
	rows = details(t)
	if len(rows) != 2 {
		t.Fatalf("detail rows after round 3 = %+v, want 2", rows)
	}
	sum := 0.0
	for _, r := range rows {
		if r.BillId != b3.Id {
			t.Fatalf("detail row of wrong bill: %+v (want %d)", r, b3.Id)
		}
		if r.QuotaStart != 0 { // 历史被抹：期初退回 0，期末是全量读数
			t.Fatalf("detail start = %v, want 0 (unknown past)", r.QuotaStart)
		}
		sum += r.FaceUsd
	}
	if diff := sum - b3.FaceUsd; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("scaled faces sum %v != bill face %v", sum, b3.FaceUsd)
	}

	// 读接口：家族口径放行本供应商，按面额倒序。
	e := &Suppliers{}
	e.Orm = db
	caller := channels.Caller{UserID: 1, Username: "admin", AllData: true}
	var out []dto.SettleBillChannelRow
	if err := e.SettleBillChannels(ctx, caller, 611, int(b3.Id), &out); err != nil {
		t.Fatalf("read bill channels: %v", err)
	}
	if len(out) != 2 || out[0].FaceUsd < out[1].FaceUsd {
		t.Fatalf("read rows = %+v, want 2 face-descending", out)
	}
	for _, r := range out { // 折扣随账单冻结（该批次面价 1）：结算金额 = 面额 × 折扣
		if r.Rate != 1 || r.PayableUsd != r.FaceUsd {
			t.Fatalf("read row rate/payable = %+v, want rate 1 payable = face", r)
		}
	}
	if err := e.SettleBillChannels(ctx, caller, 999, int(b3.Id), &out); err == nil {
		t.Fatalf("read of a non-supplier target must fail")
	}
}
