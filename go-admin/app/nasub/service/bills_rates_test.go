package service

import (
	"context"
	"testing"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

// 每日账单链与特殊折扣申请：账单链就是水位（期初=上一条期末），折扣在
// 记账时点冻结（通过的模板特殊折扣 > 模板价 > 1），结算 = 勾选账单置为
// 已结算并指向结账流水。

func seedBillChannel(t *testing.T, db *gorm.DB, id, owner int, tplID *int, quota float64) {
	t.Helper()
	if err := db.Create(&models.Channel{Id: id, OwnerUserId: owner, AdminId: createByOf(t, db, owner),
		TemplateId: tplID, CachedUsedQuota: &quota}).Error; err != nil {
		t.Fatalf("seed bill channel %d: %v", id, err)
	}
}

func seedBillTemplate(t *testing.T, db *gorm.DB, name string, rate float64) int {
	t.Helper()
	tpl := models.Template{Name: name, SettleRate: rate}
	if err := db.Create(&tpl).Error; err != nil {
		t.Fatalf("seed template %s: %v", name, err)
	}
	return int(tpl.Id)
}

func TestFreezeDailyBillsChain(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	// 时间注入：每次冻结推进一天（(channel, day) 唯一索引 = 每天一条）。
	day := time.Now().UTC()
	defer func(orig func() time.Time) { dailyNow = orig }(dailyNow)
	dailyNow = func() time.Time { return day }
	seedFamilyUser(t, db, 601, "m", 1)
	seedFamilyProfile(t, db, 601, models.LevelMaster)
	seedFamilyUser(t, db, 602, "s", 601)
	seedFamilyProfile(t, db, 602, models.LevelSub)
	tplID := seedBillTemplate(t, db, "tpl-a", 0.5)
	seedBillChannel(t, db, 11, 601, &tplID, 100)
	seedBillChannel(t, db, 12, 602, &tplID, 60)
	seedBillChannel(t, db, 13, 603, &tplID, 999) // owner 无档案：不记账

	// 第一轮：两条账单（面额 = 增量 × 0.5 单位），折扣随模板价 0.5。
	n, err := FreezeDailyBills(ctx, db)
	if err != nil {
		t.Fatalf("freeze: %v", err)
	}
	if n != 2 {
		t.Fatalf("frozen = %d, want 2", n)
	}
	var b11, b12 models.SettleBill
	db.Where("channel_id = 11").First(&b11)
	db.Where("channel_id = 12").First(&b12)
	if b11.QuotaStart != 0 || b11.QuotaEnd != 100 || b11.FaceUsd != 50 || b11.Rate != 0.5 || b11.PayableUsd != 25 || b11.Status != models.BillUnsettled {
		t.Fatalf("bill 11 = %+v, want 0→100 face 50 rate .5 payable 25 unsettled", b11)
	}
	if b12.FaceUsd != 30 || b12.PayableUsd != 15 {
		t.Fatalf("bill 12 = %+v, want face 30 payable 15", b12)
	}

	// 幂等：同日重跑（节点已在期末），零增量不落新账。
	if n, err := FreezeDailyBills(ctx, db); err != nil || n != 0 {
		t.Fatalf("rerun = %d bills err %v, want 0/nil", n, err)
	}

	// 增量链（次日）：快照涨到 160 → 新账单 100→160。
	day = day.AddDate(0, 0, 1)
	q := 160.0
	db.Model(&models.Channel{}).Where("id = 11").Update("cached_used_quota", q)
	if n, err := FreezeDailyBills(ctx, db); err != nil || n != 1 {
		t.Fatalf("grow = %d bills err %v, want 1/nil", n, err)
	}
	var b11b models.SettleBill
	db.Where("channel_id = 11").Order("id DESC").First(&b11b)
	if b11b.QuotaStart != 100 || b11b.QuotaEnd != 160 || b11b.PayableUsd != 15 {
		t.Fatalf("chain bill = %+v, want 100→160 payable 15", b11b)
	}

	// 生效折扣（再次日）：通过的特殊折扣申请（0.2）覆盖模板价——只影响新账单。
	db.Create(&models.RateApply{TemplateId: int64(tplID), OwnerUserId: 601, Rate: 0.2, Status: models.RateApplyApproved})
	day = day.AddDate(0, 0, 1)
	q = 200.0
	db.Model(&models.Channel{}).Where("id = 11").Update("cached_used_quota", q)
	if n, err := FreezeDailyBills(ctx, db); err != nil || n != 1 {
		t.Fatalf("special rate = %d bills err %v, want 1/nil", n, err)
	}
	var b11c models.SettleBill
	db.Where("channel_id = 11").Order("id DESC").First(&b11c)
	if b11c.QuotaStart != 160 || b11c.Rate != 0.2 || b11c.PayableUsd != 4 {
		t.Fatalf("special bill = %+v, want 160→200 rate .2 payable 4", b11c)
	}

	// 家族折扣（第五天）：子供应商同模板渠道的新账单也按总代的折扣计价
	// （总代的申请覆盖家族，子代理无需重复申请）。
	day = day.AddDate(0, 0, 1)
	q = 80.0
	db.Model(&models.Channel{}).Where("id = 12").Update("cached_used_quota", q)
	if n, err := FreezeDailyBills(ctx, db); err != nil || n != 1 {
		t.Fatalf("family rate = %d bills err %v, want 1/nil", n, err)
	}
	var b12b models.SettleBill
	db.Where("channel_id = 12").Order("id DESC").First(&b12b)
	if b12b.QuotaStart != 60 || b12b.Rate != 0.2 || b12b.PayableUsd != 2 {
		t.Fatalf("sub family bill = %+v, want 60→80 rate .2 payable 2 (master's apply)", b12b)
	}

	// 站点重置（第六天）：读数跌破节点不记账（节点保持，涨回后再计费）。
	day = day.AddDate(0, 0, 1)
	q = 50.0
	db.Model(&models.Channel{}).Where("id = 11").Update("cached_used_quota", q)
	if n, err := FreezeDailyBills(ctx, db); err != nil || n != 0 {
		t.Fatalf("reset = %d bills err %v, want 0/nil", n, err)
	}
}

func TestBillSettlementFlow(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	seedFamilyUser(t, db, 701, "m", 1)
	seedFamilyProfile(t, db, 701, models.LevelMaster)
	seedFamilyUser(t, db, 702, "s", 701)
	seedFamilyProfile(t, db, 702, models.LevelSub)
	tplID := seedBillTemplate(t, db, "tpl-b", 1)
	seedBillChannel(t, db, 21, 701, &tplID, 100)
	seedBillChannel(t, db, 22, 702, &tplID, 40)
	if _, err := FreezeDailyBills(ctx, db); err != nil {
		t.Fatalf("freeze: %v", err)
	}
	var bills []models.SettleBill
	db.Order("id").Find(&bills) // [701 的账单 face 50, 702 的账单 face 20]
	if len(bills) != 2 {
		t.Fatalf("bills = %d, want 2", len(bills))
	}
	bM, bS := bills[0].Id, bills[1].Id

	e := &Suppliers{}
	e.Orm = db
	allData := channels.Caller{UserID: 1, Username: "admin", AllData: true}

	// 结账弹窗：家族全部未结算账单（合计 = 面额 70 / 应付 70）。
	out := dto.SettleBillsResp{}
	q := dto.SettleItemsReq{}
	q.PageIndex, q.PageSize = 1, 10
	if err := e.SettleItems(ctx, allData, 701, q, &out); err != nil {
		t.Fatalf("settle items: %v", err)
	}
	if out.Count != 2 || out.FaceTotal != 70 || out.PayableTotal != 70 || len(out.Bills) != 2 {
		t.Fatalf("items = count %d face %v payable %v rows %d, want 2/70/70/2",
			out.Count, out.FaceTotal, out.PayableTotal, len(out.Bills))
	}

	// 闸门：子供应商不能被直接结算。
	if err := e.RecordSettlement(ctx, allData, dto.SettlementReq{Id: 702, AmountUsd: 1, BillIds: []int{bS}}, 1, "admin"); err == nil {
		t.Fatal("settling a sub directly must be rejected")
	}
	// 对总代结算家族账单：两账单置为已结算并指向流水。
	if err := e.RecordSettlement(ctx, allData, dto.SettlementReq{Id: 701, AmountUsd: 70, BillIds: []int{bM, bS}}, 1, "admin"); err != nil {
		t.Fatalf("settle family: %v", err)
	}
	var settled models.SettleBill
	db.Where("id = ?", bS).First(&settled)
	if settled.Status != models.BillSettled || settled.SettlementId == 0 || settled.SettledAt == nil {
		t.Fatalf("sub bill after settle = %+v, want settled with settlement link", settled)
	}
	// 重复结算同一批账单：全部无效，拒绝。
	if err := e.RecordSettlement(ctx, allData, dto.SettlementReq{Id: 701, AmountUsd: 70, BillIds: []int{bM, bS}}, 1, "admin"); err == nil {
		t.Fatal("settling settled bills must be rejected")
	}
	// 三数：家族待结清零，已结 = 面额合计（70）。
	if got := pendingOf(ctx, db, familyUserIDs(ctx, db, 701)); got != 0 {
		t.Fatalf("pending after settle = %v, want 0", got)
	}
	if got := settledOf(ctx, db, familyUserIDs(ctx, db, 701)); got != 70 {
		t.Fatalf("settled after settle = %v, want 70", got)
	}
	// 列表三列（家族口径：总代行含子供应商账单的汇总）。
	sums := settleSumsOf(ctx, db, []int{701, 702})
	if sums[701].settled != 50 || sums[701].pending != 0 || sums[702].settled != 20 {
		t.Fatalf("sums = %+v, want 701 settled 50 / 702 settled 20", sums)
	}
	// 流水回放：新结算的明细来自账单（bill → SettlementItemRow 同形）。
	var st models.Settlement
	db.Where("user_id = 701").Order("id DESC").First(&st)
	trail := itemsBySettlement(ctx, db, []int{st.Id})
	if len(trail[st.Id]) != 2 {
		t.Fatalf("trail = %d rows, want 2 (bills as frozen lines)", len(trail[st.Id]))
	}

	// 对账单（家族口径）：期间渠道消耗覆盖子供应商的账单，与三数一致。
	now := time.Now().Unix()
	stOut := dto.Statement{}
	if err := e.Statement(ctx, allData, 701, now-3600, now+3600, &stOut); err != nil {
		t.Fatalf("statement: %v", err)
	}
	if len(stOut.Channels) != 2 || stOut.PeriodUsedUsd != 70 || stOut.PeriodPayableUsd != 70 {
		t.Fatalf("statement = %d channels used %v payable %v, want 2/70/70 (family bills)",
			len(stOut.Channels), stOut.PeriodUsedUsd, stOut.PeriodPayableUsd)
	}
}

func TestRateApplyFlow(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	seedFamilyRole(t, db, "nasub_portal")
	seedFamilyUser(t, db, 801, "s", 1)
	seedFamilyProfile(t, db, 801, models.LevelSupplier)
	tplID := seedBillTemplate(t, db, "tpl-c", 1)
	tplID2 := seedBillTemplate(t, db, "tpl-c2", 1)
	other := seedBillTemplate(t, db, "tpl-d", 1)
	seedBillChannel(t, db, 31, 801, &tplID, 0)
	seedBillChannel(t, db, 32, 801, &tplID2, 0)

	s := &RateApplies{}
	s.Orm = db
	// 非供应商拒绝。
	if _, _, err := s.Create(ctx, 999, "x", dto.RateApplyCreateReq{TemplateId: int64(tplID), Rate: 0.5}); err == nil {
		t.Fatal("non-supplier applying must be rejected")
	}
	// 折扣越界拒绝。
	if _, _, err := s.Create(ctx, 801, "s", dto.RateApplyCreateReq{TemplateId: int64(tplID), Rate: 0}); err == nil {
		t.Fatal("rate 0 must be rejected")
	}
	// 渠道没在用的模板拒绝。
	if _, _, err := s.Create(ctx, 801, "s", dto.RateApplyCreateReq{TemplateId: int64(other), Rate: 0.5}); err == nil {
		t.Fatal("template not in use must be rejected")
	}
	// 不同模板各自独立待审批。
	otherTplApplyID, voided, err := s.Create(ctx, 801, "s", dto.RateApplyCreateReq{TemplateId: int64(tplID2), Rate: 0.7})
	if err != nil || voided != 0 {
		t.Fatalf("create tpl2: id=%d voided=%d err=%v", otherTplApplyID, voided, err)
	}
	// 同模板多次提交：旧的待审批自动作废，只保留最新一条待审核。
	idOld1, voided, err := s.Create(ctx, 801, "s", dto.RateApplyCreateReq{TemplateId: int64(tplID), Rate: 0.3, Reason: "第一次申请"})
	if err != nil || voided != 0 {
		t.Fatalf("create 1st: id=%d voided=%d err=%v", idOld1, voided, err)
	}
	idOld2, voided, err := s.Create(ctx, 801, "s", dto.RateApplyCreateReq{TemplateId: int64(tplID), Rate: 0.35, Reason: "改一下"})
	if err != nil || voided != 1 {
		t.Fatalf("create 2nd (supersede 1st): id=%d voided=%d err=%v", idOld2, voided, err)
	}
	id, voided, err := s.Create(ctx, 801, "s", dto.RateApplyCreateReq{TemplateId: int64(tplID), Rate: 0.4, Reason: "最终版"})
	if err != nil || voided != 1 {
		t.Fatalf("create 3rd (supersede 2nd): id=%d voided=%d err=%v", id, voided, err)
	}
	var old1, old2, latest, tpl2Row models.RateApply
	db.First(&old1, idOld1)
	db.First(&old2, idOld2)
	db.First(&latest, id)
	db.First(&tpl2Row, otherTplApplyID)
	if old1.Status != models.RateApplyVoided || old2.Status != models.RateApplyVoided {
		t.Fatalf("previous pending applies must be voided: old1=%d old2=%d", old1.Status, old2.Status)
	}
	if latest.Status != models.RateApplyPending {
		t.Fatalf("latest apply must stay pending: %d", latest.Status)
	}
	if tpl2Row.Status != models.RateApplyPending {
		t.Fatalf("other template pending apply must not be voided: %d", tpl2Row.Status)
	}
	// 已作废的申请不可审批。
	if err := s.Review(ctx, idOld1, true, 1, "admin"); err == nil {
		t.Fatal("reviewing a voided apply must be rejected")
	}
	// 审批最新一条：通过后不可重复处理。
	if err := s.Review(ctx, id, true, 1, "admin"); err != nil {
		t.Fatalf("approve: %v", err)
	}
	var row models.RateApply
	db.First(&row, id)
	if row.Status != models.RateApplyApproved || row.ReviewedBy != 1 || row.ReviewedAt == nil {
		t.Fatalf("approved row = %+v", row)
	}
	if err := s.Review(ctx, id, false, 1, "admin"); err == nil {
		t.Fatal("re-reviewing must be rejected")
	}
	// 生效折扣解析：最新通过的申请覆盖旧申请与模板价；新申请不作废已通过的历史记录。
	id2, voided, err := s.Create(ctx, 801, "s", dto.RateApplyCreateReq{TemplateId: int64(tplID), Rate: 0.6})
	if err != nil || voided != 0 {
		t.Fatalf("create after approved: id=%d voided=%d err=%v", id2, voided, err)
	}
	db.First(&row, id)
	if row.Status != models.RateApplyApproved {
		t.Fatalf("already approved apply must stay approved, got %d", row.Status)
	}
	if err := s.Review(ctx, id2, true, 1, "admin"); err != nil {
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
	if count != 5 || len(own) != 5 {
		t.Fatalf("own rows = %d/%d, want 5/5", count, len(own))
	}
	for _, r := range own {
		if r.TemplateId == int64(tplID) && (r.EffectiveRate != 0.6 || r.TemplateName != "tpl-c") {
			t.Fatalf("own row = %+v, want effective 0.6 tpl-c", r)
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

// P0 #6: 渠道当天消费后被软删除，每日账单冻结仍须正常出账，与对账页 Unscoped() 口径一致。
func TestFreezeDailyBillsIncludesSoftDeletedChannels(t *testing.T) {
	db := familyDB(t)
	ctx := context.Background()
	day := time.Now().UTC()
	defer func(orig func() time.Time) { dailyNow = orig }(dailyNow)
	dailyNow = func() time.Time { return day }

	seedFamilyUser(t, db, 701, "sup-del", 1)
	seedFamilyProfile(t, db, 701, models.LevelSupplier)
	tplID := seedBillTemplate(t, db, "tpl-del", 0.8)
	seedBillChannel(t, db, 77, 701, &tplID, 200)
	if err := channels.SoftDeleteChannel(ctx, db, 77, 1); err != nil {
		t.Fatalf("soft delete: %v", err)
	}

	n, err := FreezeDailyBills(ctx, db)
	if err != nil {
		t.Fatalf("freeze: %v", err)
	}
	if n != 1 {
		t.Fatalf("frozen = %d, want 1 (soft-deleted channel with spend must be billed)", n)
	}
	var b models.SettleBill
	if err := db.Where("channel_id = ?", 77).First(&b).Error; err != nil {
		t.Fatalf("bill for soft-deleted channel missing: %v", err)
	}
	if b.QuotaEnd != 200 {
		t.Fatalf("bill quota_end = %v, want 200", b.QuotaEnd)
	}
}

// 工作台折扣信息（启用渠道模板一行一条）：只含启用中的渠道所挂的模板，
// 生效折扣按「自己最新通过 > 总代家族 > 模板参考价」解析，待审批不打折，
// 名字/站点就地过滤。
func TestOwnTemplatesDiscountView(t *testing.T) {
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
	tplA := seedBillTemplate(t, db, "tpl-alpha", 0.8)
	tplB := seedBillTemplate(t, db, "tpl-beta", 1)
	tplC := seedBillTemplate(t, db, "tpl-gamma", 0.9)
	db.Model(&models.Template{}).Where("id IN ?", []int{tplA, tplC}).Update("pool_id", 1) // pool-a
	db.Model(&models.Template{}).Where("id = ?", tplB).Update("pool_id", 2)               // pool-b

	// 渠道：41/42 启用挂 A，43 停用挂 A，44 启用挂 B，45 软删挂 A，46 启用无模板。
	seed := func(id, owner, want int, tpl *int) {
		t.Helper()
		ch := models.Channel{Id: id, OwnerUserId: owner, AdminId: createByOf(t, db, owner), WantStatus: want, TemplateId: tpl}
		if err := db.Create(&ch).Error; err != nil {
			t.Fatalf("seed channel %d: %v", id, err)
		}
	}
	tplAInt, tplBInt, tplCInt := tplA, tplB, tplC
	seed(41, 902, 1, &tplAInt)
	seed(42, 902, 1, &tplAInt)
	seed(43, 902, 2, &tplAInt) // 停用：不进折扣视图
	seed(44, 902, 1, &tplBInt)
	seed(45, 902, 1, &tplAInt)
	db.Delete(&models.Channel{}, 45) // 软删：不进折扣视图
	seed(46, 902, 1, nil)            // 无模板：无处打折
	seed(47, 902, 1, &tplCInt)

	s := &RateApplies{}
	s.Orm = db
	// 总代在 A 与 C 的家族折扣（0.5）；自己在 A 的通过申请（0.6）应盖过它；
	// 自己在 B 只有待审批（0.7）——通过前账单仍按参考价。
	if err := db.Create(&models.RateApply{TemplateId: int64(tplA), OwnerUserId: 901, Rate: 0.5, Status: models.RateApplyApproved}).Error; err != nil {
		t.Fatalf("seed family apply A: %v", err)
	}
	if err := db.Create(&models.RateApply{TemplateId: int64(tplC), OwnerUserId: 901, Rate: 0.5, Status: models.RateApplyApproved}).Error; err != nil {
		t.Fatalf("seed family apply C: %v", err)
	}
	if err := db.Create(&models.RateApply{TemplateId: int64(tplA), OwnerUserId: 902, Rate: 0.6, Status: models.RateApplyApproved}).Error; err != nil {
		t.Fatalf("seed own apply A: %v", err)
	}
	if err := db.Create(&models.RateApply{TemplateId: int64(tplB), OwnerUserId: 902, Rate: 0.7, Status: models.RateApplyPending}).Error; err != nil {
		t.Fatalf("seed own apply B: %v", err)
	}

	list := make([]dto.RateApplyTemplateRow, 0)
	var total int64
	if err := s.OwnTemplates(ctx, 902, dto.RateTemplatesGetReq{}, &list, &total); err != nil {
		t.Fatalf("own templates: %v", err)
	}
	if total != 3 || len(list) != 3 {
		t.Fatalf("rows = %d/%d, want 3/3 (enabled templates only): %+v", total, len(list), list)
	}
	if list[0].TemplateId != int64(tplA) || list[0].RefRate != 0.8 || list[0].Rate != 0.6 || list[0].Channels != 2 || list[0].Pending {
		t.Fatalf("tplA row = %+v, want ref .8 rate .6 channels 2 no pending (own beats family)", list[0])
	}
	if list[0].PoolName != "pool-a" || list[0].TemplateName != "tpl-alpha" {
		t.Fatalf("tplA labels = %+v, want tpl-alpha/pool-a", list[0])
	}
	if list[1].TemplateId != int64(tplB) || list[1].Rate != 1 || list[1].Channels != 1 || !list[1].Pending {
		t.Fatalf("tplB row = %+v, want rate 1 (pending apply does not discount) with pending flag", list[1])
	}
	if list[2].TemplateId != int64(tplC) || list[2].Rate != 0.5 || list[2].Channels != 1 || list[2].Pending {
		t.Fatalf("tplC row = %+v, want rate .5 (master family discount covers the sub)", list[2])
	}

	// 过滤：名字模糊与站点。
	byName := make([]dto.RateApplyTemplateRow, 0)
	var filtered int64
	if err := s.OwnTemplates(ctx, 902, dto.RateTemplatesGetReq{TemplateName: "alpha"}, &byName, &filtered); err != nil {
		t.Fatalf("filter name: %v", err)
	}
	if filtered != 1 || len(byName) != 1 || byName[0].TemplateId != int64(tplA) {
		t.Fatalf("name filter = %+v/%d, want only tpl-alpha", byName, filtered)
	}
	byPool := make([]dto.RateApplyTemplateRow, 0)
	if err := s.OwnTemplates(ctx, 902, dto.RateTemplatesGetReq{PoolId: 2}, &byPool, &filtered); err != nil {
		t.Fatalf("filter pool: %v", err)
	}
	if filtered != 1 || len(byPool) != 1 || byPool[0].TemplateId != int64(tplB) {
		t.Fatalf("pool filter = %+v/%d, want only tpl-beta", byPool, filtered)
	}

	// 分页：每页 2 条，第二页只剩最后一行；翻过末页得到空页。
	paged := make([]dto.RateApplyTemplateRow, 0)
	pq := dto.RateTemplatesGetReq{}
	pq.PageIndex, pq.PageSize = 2, 2
	if err := s.OwnTemplates(ctx, 902, pq, &paged, &total); err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if total != 3 || len(paged) != 1 || paged[0].TemplateId != int64(tplC) {
		t.Fatalf("page 2 = %+v/%d, want only tplC with total 3", paged, total)
	}
	pq.PageIndex = 3
	if err := s.OwnTemplates(ctx, 902, pq, &paged, &total); err != nil {
		t.Fatalf("page 3: %v", err)
	}
	if total != 3 || len(paged) != 0 {
		t.Fatalf("page 3 = %+v/%d, want empty page with total 3", paged, total)
	}
}
