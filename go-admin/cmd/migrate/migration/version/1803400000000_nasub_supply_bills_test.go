package version

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

// 口径切换之前的两张表（切换前的列布局）：渠道主表没有分组与出账水位，
// 账单表是渠道粒度、(channel_id, bill_date) 唯一。测试用它们铺出存量库，
// 再跑完整的迁移入口——加列、换索引、清理与结转走的是线上一模一样的路径。
type legacySupply struct {
	common.Model
	OwnerUserId int
	AdminId     int
	Label       string `gorm:"size:64"`
	Type        int
	KeyCount    int
	common.ControlBy
	common.ModelTime
}

func (*legacySupply) TableName() string { return "nasub_supply" }

type legacySettleBill struct {
	common.Model
	OwnerUserId  int     `gorm:"index"`
	ChannelId    int     `gorm:"uniqueIndex:uniq_bill_date"`
	BillDate     string  `gorm:"size:10;uniqueIndex:uniq_bill_date"`
	ChannelName  string  `gorm:"size:128"`
	QuotaStart   float64 `gorm:"type:decimal(18,6);not null;default:0"`
	QuotaEnd     float64 `gorm:"type:decimal(18,6);not null;default:0"`
	WindowStart  int64
	WindowEnd    int64
	FaceUsd      float64 `gorm:"type:decimal(18,6)"`
	Rate         float64 `gorm:"type:decimal(18,6)"`
	PayableUsd   float64 `gorm:"type:decimal(18,6)"`
	Status       int
	SettlementId int
	SettledAt    *int64
	common.ControlBy
	common.ModelTime
}

func (*legacySettleBill) TableName() string { return "nasub_settle_bill" }

// batchOf reads one batch row (id must exist).
func batchOf(t *testing.T, db *gorm.DB, id int) models.Supply {
	t.Helper()
	var s models.Supply
	if err := db.Where("id = ?", id).First(&s).Error; err != nil {
		t.Fatalf("read batch %d: %v", id, err)
	}
	return s
}

// 存量库上的口径切换：无主表渠道连同投放/核对行/账单/旧明细硬删（已推送
// 的远端渠道列进审计清单）；归属人不是供应商的、已结算却找不到流水的、
// 渠道已不存在的账单删除；其余未结算渠道账单按批次并成一条期初账单（含
// 软删渠道的）；出账水位按各渠道最新账单期末（没账单的退回旧冻结明细）
// 初始化；缺分组的批次按模板补齐；旧唯一索引摘除。重跑一遍什么都不再改。
func TestSupplyBillsCutover(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	for _, m := range []any{&legacySupply{}, &legacySettleBill{}, &models.Channel{}, &models.ChannelPlacement{},
		&models.BillCheck{}, &models.SettlementItem{}, &models.Settlement{}, &models.ChannelGroup{},
		&models.Template{}, &models.PortalProfile{}, &models.AuditLog{}, &common.Migration{}} {
		if err := db.AutoMigrate(m); err != nil {
			t.Fatalf("migrate %T: %v", m, err)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	a, b, c, ghost := 1, 2, 3, 999
	// 供应商 5；7 有渠道但不是供应商（账单永远结不了）。
	must(db.Create(&models.PortalProfile{UserId: 5}).Error)
	g := models.ChannelGroup{Name: "cutover-g", ChannelType: 1, SettleRate: 0.5, Enabled: true}
	must(db.Create(&g).Error)
	tpl := models.Template{Name: "cutover-tpl", ChannelType: 1, GroupIds: strconv.Itoa(g.Id)}
	must(db.Create(&tpl).Error)
	// 模板分组绑定的旧单选列：本迁移的批次回填按它反查（多选 group_ids 是
	// 后来 1804800000000 的事），这里补上列铺出存量库布局。
	must(db.Exec("ALTER TABLE nasub_template ADD COLUMN group_id bigint").Error)
	must(db.Exec("UPDATE nasub_template SET group_id = ?", g.Id).Error)
	must(db.Create(&models.Settlement{Model: common.Model{Id: 1}, UserId: 5, AmountUsd: 10}).Error)
	must(db.Create(&models.Settlement{Model: common.Model{Id: 2}, UserId: 5, AmountUsd: 20}).Error)
	// 批次 A/B/D 归属供应商 5，C 归属 7；存量库的批次都没有分组列。
	for _, s := range []legacySupply{
		{Model: common.Model{Id: 1}, OwnerUserId: 5, Label: "A", Type: 1, KeyCount: 3},
		{Model: common.Model{Id: 2}, OwnerUserId: 5, Label: "B", Type: 1, KeyCount: 1},
		{Model: common.Model{Id: 3}, OwnerUserId: 7, Label: "C", Type: 1, KeyCount: 1},
		{Model: common.Model{Id: 4}, OwnerUserId: 5, Label: "D", Type: 1},
	} {
		must(db.Create(&s).Error)
	}
	tplID := int(tpl.Id)
	channel := func(id int, supply *int, tpl *int) {
		t.Helper()
		ch := models.Channel{Model: common.Model{Id: id}, OwnerUserId: 5, SupplyId: supply, TemplateId: tpl, Name: "ch"}
		must(db.Create(&ch).Error)
	}
	channel(101, &a, &tplID)
	channel(102, &a, &tplID)
	channel(103, &a, nil) // 无模板、无账单：分组不跟它，水位 0
	channel(201, &b, &tplID)
	channel(301, &c, &tplID)
	channel(501, &a, &tplID)
	must(db.Delete(&models.Channel{}, 501).Error) // 软删的渠道：未结账单照样结转
	channel(401, nil, &tplID)                     // 无主表（supply_id NULL）
	channel(402, &ghost, &tplID)                  // 指向不存在的批次
	remote := 55
	must(db.Create(&models.ChannelPlacement{ChannelId: 401, PoolId: 9, State: models.PlacementCreated,
		NewapiChannelId: &remote}).Error)
	must(db.Create(&models.BillCheck{ChannelId: 401, PoolId: 9}).Error)
	must(db.Create(&models.SettlementItem{SettlementId: 1, ChannelId: 401, UsedQuota: 30}).Error)
	// 渠道已不存在的投放 / 核对行 / 旧明细。
	must(db.Create(&models.ChannelPlacement{ChannelId: 777, PoolId: 9, State: models.PlacementPending}).Error)
	must(db.Create(&models.BillCheck{ChannelId: 777, PoolId: 9}).Error)
	must(db.Create(&models.SettlementItem{SettlementId: 1, ChannelId: 777, UsedQuota: 1}).Error)
	// 批次 B 的渠道没有账单：水位退回旧冻结明细的读数（70）。
	must(db.Create(&models.SettlementItem{SettlementId: 2, ChannelId: 201, UsedQuota: 70}).Error)

	for _, bill := range []legacySettleBill{
		{Model: common.Model{Id: 1}, OwnerUserId: 5, ChannelId: 101, BillDate: "2026-11-20",
			QuotaStart: 0, QuotaEnd: 40, FaceUsd: 4, Rate: 0.5, PayableUsd: 2, Status: 2, SettlementId: 1},
		{Model: common.Model{Id: 2}, OwnerUserId: 5, ChannelId: 101, BillDate: "2026-11-21",
			QuotaStart: 40, QuotaEnd: 100, FaceUsd: 6, Rate: 0.5, PayableUsd: 3, Status: 1},
		{Model: common.Model{Id: 3}, OwnerUserId: 5, ChannelId: 102, BillDate: "2026-11-21",
			QuotaStart: 0, QuotaEnd: 50, FaceUsd: 5, Rate: 1, PayableUsd: 5, Status: 1},
		// 已结算却找不到结账流水：删除（它不参与水位）。
		{Model: common.Model{Id: 4}, OwnerUserId: 5, ChannelId: 102, BillDate: "2026-11-22",
			QuotaStart: 50, QuotaEnd: 80, FaceUsd: 3, Rate: 1, PayableUsd: 3, Status: 2},
		// 软删渠道 501 的未结账单：结转。
		{Model: common.Model{Id: 5}, OwnerUserId: 5, ChannelId: 501, BillDate: "2026-11-22",
			QuotaStart: 0, QuotaEnd: 10, FaceUsd: 1, Rate: 0.5, PayableUsd: 0.5, Status: 1},
		// 归属人不是供应商：删除。
		{Model: common.Model{Id: 6}, OwnerUserId: 7, ChannelId: 301, BillDate: "2026-11-22",
			QuotaStart: 0, QuotaEnd: 500, FaceUsd: 50, Rate: 1, PayableUsd: 50, Status: 1},
		// 无主表渠道的账单：随渠道删除。
		{Model: common.Model{Id: 7}, OwnerUserId: 5, ChannelId: 401, BillDate: "2026-11-22",
			QuotaStart: 0, QuotaEnd: 30, FaceUsd: 3, Rate: 1, PayableUsd: 3, Status: 1},
		// 渠道行已不存在：删除。
		{Model: common.Model{Id: 8}, OwnerUserId: 5, ChannelId: 888, BillDate: "2026-11-22",
			QuotaStart: 0, QuotaEnd: 8, FaceUsd: 0.8, Rate: 1, PayableUsd: 0.8, Status: 1},
		// 有流水的已结账单：保留；它是渠道 102 最新的一条，水位读到它的期末。
		{Model: common.Model{Id: 9}, OwnerUserId: 5, ChannelId: 102, BillDate: "2026-11-23",
			QuotaStart: 80, QuotaEnd: 90, FaceUsd: 1, Rate: 1, PayableUsd: 1, Status: 2, SettlementId: 1},
	} {
		must(db.Create(&bill).Error)
	}
	// 导入留下的 NULL：软删列 / 冲销列为 NULL 的行既不是「已删除」也不是
	// 「冲销」，迁移对它们与 0 一视同仁（MySQL 演练里踩过：带软删作用域的
	// UPDATE 会漏掉 deleted_at 为 NULL 的旧行，`= 0` 的比较对 NULL 恒假）。
	for _, stmt := range []string{
		`UPDATE nasub_settle_bill SET deleted_at = NULL WHERE id = 3`,
		`UPDATE nasub_supply SET deleted_at = NULL WHERE id = 2`,
		`UPDATE nasub_settlement SET deleted_at = NULL, reverses_id = NULL WHERE id = 2`,
	} {
		must(db.Exec(stmt).Error)
	}

	must(_1803400000000NasubSupplyBills(db, "1803400000000"))

	// 结构：旧唯一索引摘掉、新的 (批次, 账单日) 唯一索引在。
	if db.Migrator().HasIndex(&legacySettleBill{}, "uniq_bill_date") {
		t.Fatal("the old (channel_id, bill_date) unique index is still there")
	}
	if !db.Migrator().HasIndex(&models.SettleBill{}, "uniq_supply_date") {
		t.Fatal("the (supply_id, bill_date) unique index was not created")
	}
	if !db.Migrator().HasTable(&models.SettleRun{}) {
		t.Fatal("nasub_settle_run was not created")
	}

	// 审计：清单与计数与库里的结果对得上。
	var auditRow models.AuditLog
	must(db.Where("action = ?", "settle.cutover").First(&auditRow).Error)
	var report cutoverReport
	must(json.Unmarshal(auditRow.Detail, &report))
	if report.PurgedChannels != 2 || report.PurgedChecks != 1 || report.PurgedBills != 1 || report.PurgedItems != 1 {
		t.Fatalf("purge counts = %+v, want 2 channels with 1 check / 1 bill / 1 item", report)
	}
	if report.PurgedRemoteTotal != 1 || len(report.PurgedRemote) != 1 || report.PurgedRemote[0].ChannelId != 401 ||
		report.PurgedRemote[0].PoolId != 9 || report.PurgedRemote[0].NewApiId != 55 {
		t.Fatalf("remote list = %+v, want channel 401 on pool 9 as new-api channel 55", report.PurgedRemote)
	}
	if report.OrphanPlacements != 1 || report.OrphanChecks != 1 || report.OrphanItems != 1 {
		t.Fatalf("orphan counts = %+v, want one placement / check / item", report)
	}
	if report.DeadBills != 3 {
		t.Fatalf("dead bills = %d, want 3 (no supplier, no payment row, no channel)", report.DeadBills)
	}
	if report.RolledBills != 3 || report.OpeningBills != 1 {
		t.Fatalf("rolled %d into %d opening bills, want 3 into 1", report.RolledBills, report.OpeningBills)
	}
	if report.GroupBackfilled < 2 || report.Watermarks != 2 {
		t.Fatalf("backfilled %d groups, %d watermarks, want ≥2 and 2", report.GroupBackfilled, report.Watermarks)
	}

	// 无主表渠道与其挂件硬删；软删的批次渠道保留。
	count := func(model any, query string, args ...any) int64 {
		t.Helper()
		var n int64
		must(db.Unscoped().Model(model).Where(query, args...).Count(&n).Error)
		return n
	}
	if n := count(&models.Channel{}, "id IN ?", []int{401, 402}); n != 0 {
		t.Fatalf("%d master-less channels survived", n)
	}
	if n := count(&models.Channel{}, "id = ?", 501); n != 1 {
		t.Fatalf("a soft-deleted channel under a batch was deleted (%d left)", n)
	}
	for _, gone := range []struct {
		model any
		query string
	}{
		{&models.ChannelPlacement{}, "channel_id IN (401, 777)"},
		{&models.BillCheck{}, "channel_id IN (401, 777)"},
		{&models.SettlementItem{}, "channel_id IN (401, 777)"},
	} {
		if n := count(gone.model, gone.query); n != 0 {
			t.Fatalf("rows of %T survived: %d", gone.model, n)
		}
	}

	// 期初批次账单：A 的三条未结渠道账单（含软删渠道的）并成一条——面额与
	// 应付是冻结值之和，折扣 = 应付 ÷ 面额，账单日取最新一条。
	var opening models.SettleBill
	must(db.Where("supply_id = ?", 1).First(&opening).Error)
	if opening.OwnerUserId != 5 || opening.SupplyLabel != "A" || opening.Type != 1 || opening.Status != models.BillUnsettled ||
		opening.BillDate != "2026-11-22" || opening.QuotaStart != 40 || opening.QuotaEnd != 160 ||
		opening.FaceUsd != 12 || opening.PayableUsd != 8.5 || opening.Rate != 8.5/12 ||
		opening.GroupId != int64(g.Id) || opening.GroupName != "cutover-g" || opening.ChannelCount != 4 {
		t.Fatalf("opening bill = %+v", opening)
	}
	var rolled []models.SettleBill
	// 账单 3 的 deleted_at 是 NULL：Unscoped 读，结转标记对它同样落下了。
	must(db.Unscoped().Where("id IN ?", []int{2, 3, 5}).Order("id").Find(&rolled).Error)
	if len(rolled) != 3 {
		t.Fatalf("rolled lines = %d, want 3", len(rolled))
	}
	for _, row := range rolled {
		if row.Status != models.BillRolled || row.RolledTo != opening.Id {
			t.Fatalf("line %d = status %d rolled_to %d, want rolled into %d", row.Id, row.Status, row.RolledTo, opening.Id)
		}
	}
	// 有流水的已结账单原样保留；其余该删的账单都不在了。
	var kept []models.SettleBill
	must(db.Where("channel_id IN ? AND status = ?", []int{101, 102}, models.BillSettled).
		Order("id").Find(&kept).Error)
	if len(kept) != 2 || kept[0].Id != 1 || kept[1].Id != 9 || kept[1].Status != models.BillSettled {
		t.Fatalf("settled lines with a payment row = %+v, want bills 1 and 9 untouched", kept)
	}
	if n := count(&models.SettleBill{}, "id IN ?", []int{4, 6, 7, 8}); n != 0 {
		t.Fatalf("%d dead bills survived", n)
	}
	if n := count(&models.SettleBill{}, "1 = 1"); n != 6 {
		t.Fatalf("bills left = %d, want 6 (1, 9, the opening bill, 3 rolled)", n)
	}

	// 分组与水位：A/B/C 按子渠道的模板补了分组；A = 100 + 90 + 10，B 退回
	// 旧明细的 70，C 的账单删了 → 0；都还没出过账（billed_at 0）。
	var supplies []models.Supply
	// 批次 B 的 deleted_at 被置成 NULL 了（见上）：读它要绕开软删作用域。
	must(db.Unscoped().Order("id").Find(&supplies).Error)
	if len(supplies) != 4 {
		t.Fatalf("supplies = %d, want 4", len(supplies))
	}
	for i, want := range []struct {
		group int
		quota float64
	}{{g.Id, 200}, {g.Id, 70}, {g.Id, 0}, {0, 0}} {
		if s := supplies[i]; s.GroupID != want.group || s.BilledQuota != want.quota || s.BilledAt != 0 {
			t.Fatalf("batch %d = group %d quota %v at %d, want group %d quota %v at 0",
				s.Id, s.GroupID, s.BilledQuota, s.BilledAt, want.group, want.quota)
		}
	}

	// 重跑（版本行丢失的恢复）：什么都不再删、不再建，水位原地不动。
	must(db.Exec("DELETE FROM sys_migration WHERE version = '1803400000000'").Error)
	must(_1803400000000NasubSupplyBills(db, "1803400000000"))
	var rerun models.AuditLog
	must(db.Where("action = ?", "settle.cutover").Order("id DESC").First(&rerun).Error)
	must(json.Unmarshal(rerun.Detail, &report))
	if report.PurgedChannels != 0 || report.DeadBills != 0 || report.RolledBills != 0 || report.OpeningBills != 0 ||
		report.OrphanPlacements != 0 || report.OrphanItems != 0 {
		t.Fatalf("a rerun changed data again: %+v", report)
	}
	if s := batchOf(t, db, 1); s.BilledQuota != 200 || s.BilledAt != 0 {
		t.Fatalf("a rerun moved the watermark: %v @%d, want 200 @0", s.BilledQuota, s.BilledAt)
	}
	if n := count(&models.SettleBill{}, "1 = 1"); n != 6 {
		t.Fatalf("bills after the rerun = %d, want the same 6", n)
	}
	var audits int64
	must(db.Model(&models.AuditLog{}).Where("action = ?", "settle.cutover").Count(&audits).Error)
	if audits != 2 {
		t.Fatalf("audit rows = %d, want one per run (2)", audits)
	}
}
