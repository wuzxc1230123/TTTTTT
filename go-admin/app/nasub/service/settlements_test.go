package service

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
	commonmodels "go-admin/common/models"
)

func settlementsDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:settle-"+strings.NewReplacer("/", "-", ":", "-").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(
		&adminmodels.SysUser{}, &adminmodels.SysRole{},
		&models.PortalProfile{}, &models.Site{}, &models.SitePushRule{},
		&models.SupplyKey{}, &models.KeyRequestLog{},
		&models.SupplyKeyChannel{}, &models.ChannelStateScanSeen{}, &models.KeyLogCursor{},
		&models.SettlementBill{}, &models.SettlementBillItem{},
		&models.SettlementOrder{}, &models.SettlementOrderItem{},
		&models.SettlementReconcile{},
		&models.SiteQuotaDay{},
		&models.DiscountGroup{}, &models.DiscountGroupItem{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func settlementsSvc(db *gorm.DB) *Settlements {
	return &Settlements{Service: service.Service{Orm: db, Log: logger.NewHelper(logger.DefaultLogger)}}
}

// billDay 折一天的开始/结束 unix 秒（UTC，与 dayRange 同口径——测试在任何
// 时区的机器上跑，播种与出账都落在同一 UTC 日，不随宿主机时区漂移）。
func billDay(t *testing.T, date string) (int64, int64) {
	t.Helper()
	d, err := time.ParseInLocation("2006-01-02", date, time.UTC)
	if err != nil {
		t.Fatalf("parse %s: %v", date, err)
	}
	return d.Unix(), d.AddDate(0, 0, 1).Unix()
}

// seedSettlementWorld 播一个两站点两供应商一带子代理的世界：
//
//   - supplier1（101，openai 密钥）在 site1（unit=500000）与 site2（unit=0
//     → 兜 500000）都有用量；site1 推送规则：gpt-4o 0.5 启用、gpt-4o-mini
//     0.1 停用（→ 面值）、claude-3 0.8 启用；site2 没有 openai 规则（→ 面值）；
//   - supplier2（102，anthropic 密钥）在 site2：claude-3 0.2 启用；
//   - sub1（103，子代理角色、无档案）同样有用量——无创建者的遗留子账号
//     保持自账（宁多算不丢账）；admin（104，两个工作台角色都不挂）是平
//     台号，不出账。
//
// 期望（2026-12-08 当天）：
//
//	supplier1: usage = 3.5, amount = 1.9（claude-3 1.0×0.8 + gpt-4o 1.5×0.5
//	                                          + gpt-4o-mini 1.0×0.1——停用行
//	                                          折扣照算，行启停不参与结算）
//	  · gpt-4o 有效折扣 = 1.0/1.5 ≈ 0.666667（跨站点混折扣的加权口径）
//	  · rows = 4
//	supplier2: usage = 1.0, amount = 0.2, rows = 1
//	sub1:      usage = 2.0, amount = 1.0（gpt-4o 2.0×0.5）, rows = 1
//	admin:     无账单（平台号）
func seedSettlementWorld(t *testing.T, db *gorm.DB, date string) {
	t.Helper()
	dayStart, _ := billDay(t, date)

	if err := db.Create(&adminmodels.SysRole{RoleId: 5, RoleName: "供应商", RoleKey: models.RoleKeyPortal}).Error; err != nil {
		t.Fatalf("seed supplier role: %v", err)
	}
	if err := db.Create(&adminmodels.SysRole{RoleId: 6, RoleName: "子供应商", RoleKey: models.RoleKeyPortalSub}).Error; err != nil {
		t.Fatalf("seed sub role: %v", err)
	}
	users := []adminmodels.SysUser{
		{UserId: 101, Username: "supplier1", NickName: "甲供应商", RoleId: 5, Status: "2"},
		{UserId: 102, Username: "supplier2", NickName: "乙供应商", RoleId: 5, Status: "2"},
		{UserId: 103, Username: "sub1", RoleId: 6, Status: "2"},
		{UserId: 104, Username: "admin", RoleId: 1, Status: "2"},
	}
	for i := range users {
		if err := db.Create(&users[i]).Error; err != nil {
			t.Fatalf("seed user %d: %v", users[i].UserId, err)
		}
	}
	profiles := []models.PortalProfile{
		{UserId: 101, Level: models.LevelSupplier},
		{UserId: 102, Level: models.LevelSupplier},
	}
	for i := range profiles {
		if err := db.Create(&profiles[i]).Error; err != nil {
			t.Fatalf("seed profile %d: %v", profiles[i].UserId, err)
		}
	}

	sites := []models.Site{
		{Model: commonmodels.Model{Id: 1}, Name: "site1", BaseUrl: "https://s1.example.com", Platform: "newapi_token", Enabled: true, QuotaPerUnit: 500000},
		{Model: commonmodels.Model{Id: 2}, Name: "site2", BaseUrl: "https://s2.example.com", Platform: "newapi_token", Enabled: true, QuotaPerUnit: 0},
	}
	for i := range sites {
		if err := db.Create(&sites[i]).Error; err != nil {
			t.Fatalf("seed site %d: %v", sites[i].Id, err)
		}
	}
	rules := []models.SitePushRule{
		{Model: commonmodels.Model{Id: 1}, SiteId: 1, ChannelType: "openai", GroupName: "default", Split: 1, Enabled: true,
			Models: `[{"model":"gpt-4o","rate":0.5,"enabled":true},{"model":"gpt-4o-mini","rate":0.1,"enabled":false},{"model":"claude-3","rate":0.8,"enabled":true}]`},
		{Model: commonmodels.Model{Id: 2}, SiteId: 2, ChannelType: "anthropic", GroupName: "default", Split: 1, Enabled: true,
			Models: `[{"model":"claude-3","rate":0.2,"enabled":true}]`},
	}
	for i := range rules {
		if err := db.Create(&rules[i]).Error; err != nil {
			t.Fatalf("seed rule %d: %v", rules[i].Id, err)
		}
	}

	keys := []models.SupplyKey{
		{Model: commonmodels.Model{Id: 1}, OwnerUserId: 101, ChannelType: "openai", Label: "s1-batch", SubmitId: "seed-1"},
		{Model: commonmodels.Model{Id: 2}, OwnerUserId: 102, ChannelType: "anthropic", Label: "s2-batch", SubmitId: "seed-2"},
		{Model: commonmodels.Model{Id: 3}, OwnerUserId: 103, ChannelType: "openai", Label: "sub-batch", SubmitId: "seed-3"},
		{Model: commonmodels.Model{Id: 4}, OwnerUserId: 104, ChannelType: "openai", Label: "admin-batch", SubmitId: "seed-4"},
	}
	for i := range keys {
		if err := db.Create(&keys[i]).Error; err != nil {
			t.Fatalf("seed key %d: %v", keys[i].Id, err)
		}
	}

	logId := int64(0)
	log := func(siteId, keyId, owner int, model string, quota int64, offset int64) {
		logId++
		row := models.KeyRequestLog{
			SiteId: int64(siteId), LogId: logId, CreatedAt: dayStart + offset,
			SupplyKeyId: keyId, ChannelRowId: keyId, NewapiChannelId: keyId,
			OwnerUserId: owner, ModelName: model, Quota: quota,
		}
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("seed log %d: %v", logId, err)
		}
	}
	log(1, 1, 101, "gpt-4o", 500000, 100)      // 1.0 × 0.5
	log(1, 1, 101, "gpt-4o-mini", 500000, 200) // 1.0 × 0.1（停用行折扣照算）
	log(1, 1, 101, "claude-3", 500000, 300)    // 1.0 × 0.8
	log(2, 1, 101, "gpt-4o", 250000, 400)      // 0.5 × 面值（site2 无 openai 规则；unit 兜 500000）
	log(2, 2, 102, "claude-3", 500000, 500)    // 1.0 × 0.2
	log(1, 3, 103, "gpt-4o", 1000000, 600)     // 子代理：自己一本账 2.0 × 0.5
	log(1, 4, 104, "gpt-4o", 1000000, 700)     // 平台号：不出账
}

// RunDaily 出账：数学（折扣三态/面值兜底/换算单位兜底/跨站点加权折扣）、
// 出账主体（供应商与子代理各自一本账，平台号不出账）、明细与账单的 Σ 一致。
func TestSettlementRunDailyMath(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()

	n, err := s.RunDaily(ctx, "2026-12-08", "测试", false)
	if err != nil || n != 3 {
		t.Fatalf("run daily: n=%d err=%v, want 3 bills", n, err)
	}

	var bill1 models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-08").First(&bill1).Error; err != nil {
		t.Fatalf("bill of supplier1: %v", err)
	}
	if bill1.UsageUsd != 3.5 || bill1.AmountUsd != 1.9 || bill1.LogRows != 4 || bill1.GeneratedName != "测试" {
		t.Fatalf("bill1 = %+v, want usage 3.5 / amount 1.9 / rows 4", bill1)
	}
	var items []models.SettlementBillItem
	db.Where("bill_id = ?", bill1.Id).Order("model_name ASC").Find(&items)
	if len(items) != 3 {
		t.Fatalf("items = %d, want 3", len(items))
	}
	// 逐项：gpt-4o 1.5/0.5→1.0、gpt-4o-mini 1.0/0.1（停用行折扣照算）、claude-3 1.0/0.8
	byName := map[string]models.SettlementBillItem{}
	for _, it := range items {
		byName[it.ModelName] = it
	}
	if it := byName["gpt-4o"]; it.UsageUsd != 1.5 || it.AmountUsd != 1.0 || it.Rate != 0.666667 {
		t.Fatalf("gpt-4o item = %+v, want usage 1.5 amount 1.0 rate 0.666667", it)
	}
	if it := byName["gpt-4o-mini"]; it.UsageUsd != 1.0 || it.AmountUsd != 0.1 || it.Rate != 0.1 {
		t.Fatalf("gpt-4o-mini item = %+v, want 0.1（停用行折扣照算）", it)
	}
	if it := byName["claude-3"]; it.UsageUsd != 1.0 || it.AmountUsd != 0.8 || it.Rate != 0.8 {
		t.Fatalf("claude-3 item = %+v, want 0.8", it)
	}

	var bill2 models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 102, "2026-12-08").First(&bill2).Error; err != nil {
		t.Fatalf("bill of supplier2: %v", err)
	}
	if bill2.UsageUsd != 1.0 || bill2.AmountUsd != 0.2 || bill2.LogRows != 1 {
		t.Fatalf("bill2 = %+v, want usage 1.0 amount 0.2", bill2)
	}

	// 子代理（103，子供应商角色、无档案）自己一本账：2.0 × 0.5
	var bill3 models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 103, "2026-12-08").First(&bill3).Error; err != nil {
		t.Fatalf("bill of sub1: %v", err)
	}
	if bill3.UsageUsd != 2.0 || bill3.AmountUsd != 1.0 || bill3.LogRows != 1 {
		t.Fatalf("bill3 = %+v, want usage 2.0 amount 1.0", bill3)
	}
	var subItems []models.SettlementBillItem
	db.Where("bill_id = ?", bill3.Id).Find(&subItems)
	if len(subItems) != 1 || subItems[0].ModelName != "gpt-4o" || subItems[0].AmountUsd != 1.0 {
		t.Fatalf("sub items = %+v", subItems)
	}

	// 平台号（104，两个工作台角色都不挂）没有账单
	var platform int64
	db.Model(&models.SettlementBill{}).Where("supplier_user_id = ?", 104).Count(&platform)
	if platform != 0 {
		t.Fatalf("platform bills = %d, want 0", platform)
	}
}

// 幂等重算：值不变不写（updated_at 不抖）；迟到日志落进重算后账单改写。
func TestSettlementIdempotentAndLateData(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()

	if _, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil {
		t.Fatalf("first run: %v", err)
	}
	var before models.SettlementBill
	db.Where("supplier_user_id = ?", 101).First(&before)
	var beforeItems int64
	db.Model(&models.SettlementBillItem{}).Where("bill_id = ?", before.Id).Count(&beforeItems)

	// 重跑同一天：数据没变 → 一张都不写，updated_at 不抖
	n, err := s.RunDaily(ctx, "2026-12-08", "定时", false)
	if err != nil || n != 0 {
		t.Fatalf("re-run: n=%d err=%v, want 0 writes", n, err)
	}
	var after models.SettlementBill
	db.Where("supplier_user_id = ?", 101).First(&after)
	if !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("updated_at moved: %v → %v", before.UpdatedAt, after.UpdatedAt)
	}
	var afterItems int64
	db.Model(&models.SettlementBillItem{}).Where("bill_id = ?", after.Id).Count(&afterItems)
	if afterItems != beforeItems {
		t.Fatalf("items = %d, want %d（软删残行不允许）", afterItems, beforeItems)
	}

	// 迟到日志：昨日一笔 gpt-4o 落进来 → 账单随之改写
	dayStart, _ := billDay(t, "2026-12-08")
	late := models.KeyRequestLog{
		SiteId: 1, LogId: 999, CreatedAt: dayStart + 800,
		SupplyKeyId: 1, ChannelRowId: 1, NewapiChannelId: 1,
		OwnerUserId: 101, ModelName: "gpt-4o", Quota: 500000,
	}
	if err := db.Create(&late).Error; err != nil {
		t.Fatalf("seed late log: %v", err)
	}
	n, err = s.RunDaily(ctx, "2026-12-08", "定时", false)
	if err != nil || n != 1 {
		t.Fatalf("re-run after late log: n=%d err=%v, want 1 write", n, err)
	}
	db.Where("supplier_user_id = ?", 101).First(&after)
	if after.UsageUsd != 4.5 || after.AmountUsd != 2.4 || after.LogRows != 5 {
		t.Fatalf("bill after late log = %+v, want usage 4.5 amount 2.4 rows 5", after)
	}
}

func TestSettlementLateLogUsesIngestedUtcDay(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()
	if _, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil {
		t.Fatalf("initial run: %v", err)
	}
	var before models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-08").First(&before).Error; err != nil {
		t.Fatal(err)
	}

	requestStart, _ := billDay(t, "2026-12-08")
	ingestStart, _ := billDay(t, "2026-12-09")
	if err := db.Create(&models.KeyRequestLog{
		SiteId: 1, LogId: 999, CreatedAt: requestStart + 50_000,
		IngestedAt:  ingestStart + 100,
		SupplyKeyId: 1, ChannelRowId: 1, NewapiChannelId: 1,
		OwnerUserId: 101, ModelName: "gpt-4o", Quota: 500000,
	}).Error; err != nil {
		t.Fatalf("seed delayed log: %v", err)
	}
	if n, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil || n != 0 {
		t.Fatalf("previous ingestion day changed: writes=%d err=%v", n, err)
	}
	var after models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-08").First(&after).Error; err != nil {
		t.Fatal(err)
	}
	if after.UsageUsd != before.UsageUsd || after.AmountUsd != before.AmountUsd || after.LogRows != before.LogRows {
		t.Fatalf("prior-day bill changed: before=%+v after=%+v", before, after)
	}
	if n, err := s.RunDaily(ctx, "2026-12-09", "定时", false); err != nil || n != 1 {
		t.Fatalf("late log ingestion-day bill: writes=%d err=%v, want one bill", n, err)
	}
	var nextDay models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-09").First(&nextDay).Error; err != nil {
		t.Fatal(err)
	}
	if nextDay.UsageUsd != 1 || nextDay.AmountUsd != 0.5 || nextDay.LogRows != 1 {
		t.Fatalf("next-day late-log bill = %+v, want usage=1 amount=0.5 rows=1", nextDay)
	}
}

func TestSettlementRecomputeDoesNotRewriteSettledBill(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()
	if _, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil {
		t.Fatalf("initial run: %v", err)
	}
	var bill models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-08").First(&bill).Error; err != nil {
		t.Fatal(err)
	}
	var order dto.SettlementOrderView
	if err := s.Settle(ctx, 101, []int{bill.Id}, 7.2, 15.12, "settled", 104, &order); err != nil {
		t.Fatalf("settle: %v", err)
	}
	var beforeItems []models.SettlementBillItem
	if err := db.Where("bill_id = ?", bill.Id).Order("model_name").Find(&beforeItems).Error; err != nil {
		t.Fatal(err)
	}
	dayStart, _ := billDay(t, "2026-12-08")
	if err := db.Create(&models.KeyRequestLog{
		SiteId: 1, LogId: 998, CreatedAt: dayStart + 900, SupplyKeyId: 1,
		ChannelRowId: 1, NewapiChannelId: 1, OwnerUserId: 101,
		ModelName: "gpt-4o", Quota: 900000,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunDaily(ctx, "2026-12-08", "manual", false); !errors.Is(err, errSettlementBillFrozen) {
		t.Fatalf("recompute error = %v, want frozen-bill error", err)
	}
	var after models.SettlementBill
	if err := db.First(&after, bill.Id).Error; err != nil {
		t.Fatal(err)
	}
	var afterItems []models.SettlementBillItem
	if err := db.Where("bill_id = ?", bill.Id).Order("model_name").Find(&afterItems).Error; err != nil {
		t.Fatal(err)
	}
	if after.UsageUsd != bill.UsageUsd || after.AmountUsd != bill.AmountUsd ||
		after.SettlementId != order.Id || !reflect.DeepEqual(beforeItems, afterItems) {
		t.Fatalf("settled bill changed: before=%+v after=%+v items before=%+v after=%+v", bill, after, beforeItems, afterItems)
	}
	var loaded dto.SettlementOrderView
	if err := s.Order(ctx, order.Id, &loaded); err != nil {
		t.Fatal(err)
	}
	if len(loaded.Bills) != 1 || loaded.Bills[0].UsageUsd != bill.UsageUsd {
		t.Fatalf("settlement order detached from frozen bill: %+v", loaded.Bills)
	}
}

func TestSettlementSnapshotReadFailureBlocksRecompute(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()
	if _, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil {
		t.Fatalf("initial run: %v", err)
	}
	var bill models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-08").First(&bill).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&models.SettlementBill{}).Where("id = ?", bill.Id).
		Update("rate_snapshot", "{").Error; err != nil {
		t.Fatal(err)
	}
	dayStart, _ := billDay(t, "2026-12-08")
	if err := db.Create(&models.KeyRequestLog{
		SiteId: 1, LogId: 997, CreatedAt: dayStart + 901, SupplyKeyId: 1,
		ChannelRowId: 1, NewapiChannelId: 1, OwnerUserId: 101,
		ModelName: "gpt-4o", Quota: 900000,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunDaily(ctx, "2026-12-08", "manual", false); err == nil {
		t.Fatal("recompute succeeded with unreadable rate snapshot")
	}
	var after models.SettlementBill
	if err := db.First(&after, bill.Id).Error; err != nil {
		t.Fatal(err)
	}
	if after.UsageUsd != bill.UsageUsd || after.AmountUsd != bill.AmountUsd {
		t.Fatalf("snapshot read failure rewrote bill: before=%+v after=%+v", bill, after)
	}
}

// Round 的出账窗口：昨日与前日全量重算（迟到对账）、更早缺单补、更早已有
// 冻结。
func TestSettlementRoundWindow(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)

	// 前日（12-07）与更早（12-04）各补一笔 supplier2 的用量：07 在重算窗
	// 内、04 在冻结窗内
	for _, tc := range []struct {
		date  string
		quota int64
	}{{"2026-12-07", 250000}, {"2026-12-04", 100000}} {
		start, _ := billDay(t, tc.date)
		row := models.KeyRequestLog{
			SiteId: 2, LogId: int64(start), CreatedAt: start + 10,
			SupplyKeyId: 2, ChannelRowId: 2, NewapiChannelId: 2,
			OwnerUserId: 102, ModelName: "claude-3", Quota: tc.quota,
		}
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("seed %s log: %v", tc.date, err)
		}
	}
	// 冻结窗内 supplier1 已有一张「错值」账单（12-04）：Round 不得改写它
	start4, _ := billDay(t, "2026-12-04")
	frozen := models.SettlementBill{
		SupplierUserId: 101, BillDate: "2026-12-04",
		UsageUsd: 999, AmountUsd: 999, LogRows: 1, GeneratedName: "旧账",
	}
	frozen.CreatedAt = time.Unix(start4, 0)
	frozen.UpdatedAt = time.Unix(start4, 0)
	if err := db.Create(&frozen).Error; err != nil {
		t.Fatalf("seed frozen bill: %v", err)
	}

	// 时钟拨到 12-09 正午（UTC）：01:00 已过 → 最新可出的账单日 = 12-08
	//（昨天），重算窗 [12-07, 12-08]、补账窗 [12-02, 12-08]；今天 12-09 无
	// 论如何不进窗口（见 TestSettlementRoundAnchorsAtYesterday）
	day9, _ := billDay(t, "2026-12-09")
	s.nowf = func() int64 { return day9 + 12*3600 }

	n := s.Round(context.Background())
	// 写账张数：12-08 三张（101/102/103）+ 12-07 一张（102）+ 12-04 一张
	// （102 缺单补）= 5；12-04 的 101 是冻结旧账，不写
	if n != 5 {
		t.Fatalf("round wrote %d bills, want 5", n)
	}

	var b8, b7, b4 models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 102, "2026-12-08").First(&b8).Error; err != nil {
		t.Fatalf("bill 12-08: %v", err)
	}
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 102, "2026-12-07").First(&b7).Error; err != nil {
		t.Fatalf("bill 12-07: %v", err)
	}
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 102, "2026-12-04").First(&b4).Error; err != nil {
		t.Fatalf("bill 12-04: %v", err)
	}
	if b7.UsageUsd != 0.5 || b7.AmountUsd != 0.1 {
		t.Fatalf("bill 12-07 = %+v, want usage 0.5 amount 0.1（250000×0.2）", b7)
	}
	if b4.UsageUsd != 0.2 || b4.AmountUsd != 0.04 {
		t.Fatalf("bill 12-04 = %+v, want usage 0.2 amount 0.04（100000×0.2）", b4)
	}

	// 冻结旧账：值与时间都没动
	var still models.SettlementBill
	db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-04").First(&still)
	if still.UsageUsd != 999 || still.UpdatedAt.Unix() != start4 {
		t.Fatalf("frozen bill touched: %+v", still)
	}

	// 再来一轮（数据没变）：一张都不写
	if n := s.Round(context.Background()); n != 0 {
		t.Fatalf("second round wrote %d bills, want 0", n)
	}

	// 迟到日志落进昨日（12-08）：第三轮改写该账单
	row := models.KeyRequestLog{
		SiteId: 2, LogId: 888, CreatedAt: day9 - 3600,
		SupplyKeyId: 2, ChannelRowId: 2, NewapiChannelId: 2,
		OwnerUserId: 102, ModelName: "claude-3", Quota: 500000,
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed late log: %v", err)
	}
	if n := s.Round(context.Background()); n != 1 {
		t.Fatalf("third round wrote %d bills, want 1（昨日重算）", n)
	}
	db.Where("supplier_user_id = ? AND bill_date = ?", 102, "2026-12-08").First(&b8)
	if b8.UsageUsd != 2.0 || b8.AmountUsd != 0.4 {
		t.Fatalf("bill 12-08 after late = %+v, want usage 2.0 amount 0.4", b8)
	}
}

// 窗口锚定昨天：今天有用量也不出账——账单只为过完的日子生成，当天半日
// 账每轮改写的口径从此钉死。
func TestSettlementRoundAnchorsAtYesterday(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	// 今天（12-09）给 supplier1 播一笔用量
	day9, _ := billDay(t, "2026-12-09")
	today := models.KeyRequestLog{
		SiteId: 1, LogId: 777, CreatedAt: day9 + 100,
		SupplyKeyId: 1, ChannelRowId: 1, NewapiChannelId: 1,
		OwnerUserId: 101, ModelName: "gpt-4o", Quota: 500000,
	}
	if err := db.Create(&today).Error; err != nil {
		t.Fatalf("seed today log: %v", err)
	}
	s := settlementsSvc(db)
	day9Noon := day9 + 12*3600
	s.nowf = func() int64 { return day9Noon }

	if n := s.Round(context.Background()); n != 3 {
		t.Fatalf("round wrote %d bills, want 3（仅 12-08 的三家）", n)
	}
	var todayBills int64
	db.Model(&models.SettlementBill{}).Where("bill_date = ?", "2026-12-09").Count(&todayBills)
	if todayBills != 0 {
		t.Fatalf("bills for today = %d, want 0（今天永不出账）", todayBills)
	}
	var yesterdayBills int64
	db.Model(&models.SettlementBill{}).Where("bill_date = ?", "2026-12-08").Count(&yesterdayBills)
	if yesterdayBills != 3 {
		t.Fatalf("bills for yesterday = %d, want 3", yesterdayBills)
	}
}

// 首出延迟：昨天的账要等日终 + 1h（UTC 01:00）之后的首轮才出——UTC
// 00:30 时最新可出账单日还是前日，昨天的用量暂不出账；01:00 整点一到即出。
func TestSettlementRoundDelayUntil0100(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	day9, _ := billDay(t, "2026-12-09")

	// 12-09 00:30 UTC：昨天（12-08）未到期——最新可出 = 12-07，本轮只补
	// 前面的缺单（本测试没有更早用量，零张）
	s.nowf = func() int64 { return day9 + 30*60 }
	if n := s.Round(context.Background()); n != 0 {
		t.Fatalf("round at 00:30 wrote %d bills, want 0（昨天未到期）", n)
	}
	var yesterdayBills int64
	db.Model(&models.SettlementBill{}).Where("bill_date = ?", "2026-12-08").Count(&yesterdayBills)
	if yesterdayBills != 0 {
		t.Fatalf("bills for yesterday at 00:30 = %d, want 0", yesterdayBills)
	}

	// 12-09 01:00 UTC 整点：昨天到期，首轮出三张
	s.nowf = func() int64 { return day9 + 3600 }
	if n := s.Round(context.Background()); n != 3 {
		t.Fatalf("round at 01:00 wrote %d bills, want 3", n)
	}
	db.Model(&models.SettlementBill{}).Where("bill_date = ?", "2026-12-08").Count(&yesterdayBills)
	if yesterdayBills != 3 {
		t.Fatalf("bills for yesterday at 01:00 = %d, want 3", yesterdayBills)
	}
}

// 日志就绪闸门：站点游标没推过日终（或还有欠账段）时，这一天的账整日让
// 路——宁可晚出，不可缺数据出账；游标收全后下一轮照常出。
func TestSettlementRoundLogReadiness(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	day8, day9 := billDay(t, "2026-12-08")
	s.nowf = func() int64 { return day9 + 12*3600 }

	// site1 有建成渠道（渠道子表带站点渠道 id）+ 游标停在 12-08 日内：
	// 12-08 的日志没收全，这一天的账让路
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
	if n := s.Round(context.Background()); n != 0 {
		t.Fatalf("round with lagging cursor wrote %d bills, want 0（12-08 让路）", n)
	}
	var bills int64
	db.Model(&models.SettlementBill{}).Count(&bills)
	if bills != 0 {
		t.Fatalf("bills = %d, want 0", bills)
	}

	// 游标推过 12-08 日终（12-09 00:30 ≥ 12-09 00:00）：就绪，三轮全出
	if err := db.Model(&models.KeyLogCursor{}).Where("site_id = ?", 1).
		Update("cursor_at", day9+1800).Error; err != nil {
		t.Fatalf("advance cursor: %v", err)
	}
	if n := s.Round(context.Background()); n != 3 {
		t.Fatalf("round after catch-up wrote %d bills, want 3", n)
	}
	db.Model(&models.SettlementBill{}).Count(&bills)
	if bills != 3 {
		t.Fatalf("bills = %d, want 3", bills)
	}

	// 欠账段（backlog_from > 0）同样拦住：有低于水位的未读旧段，即便游标
	// 已推过日终，重算也等追完欠账再动（用残缺日志重算会把账改小）
	if err := db.Model(&models.KeyLogCursor{}).Where("site_id = ?", 1).
		Updates(map[string]interface{}{"backlog_from": day8 + 7200}).Error; err != nil {
		t.Fatalf("set backlog: %v", err)
	}
	// 迟到一笔落在 12-08：欠账未清，本轮不改写
	late := models.KeyRequestLog{
		SiteId: 1, LogId: 666, CreatedAt: day8 + 800,
		SupplyKeyId: 1, ChannelRowId: 1, NewapiChannelId: 1,
		OwnerUserId: 101, ModelName: "gpt-4o", Quota: 500000,
	}
	if err := db.Create(&late).Error; err != nil {
		t.Fatalf("seed late log: %v", err)
	}
	if n := s.Round(context.Background()); n != 0 {
		t.Fatalf("round with backlog wrote %d bills, want 0（整日让路）", n)
	}
	var bill1 models.SettlementBill
	db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-08").First(&bill1)
	if bill1.UsageUsd != 3.5 {
		t.Fatalf("bill1 = %+v, want usage 3.5（欠账期间未被残缺重算改小）", bill1)
	}

	// 欠账清零：下一轮把迟到日志算进去改写
	if err := db.Model(&models.KeyLogCursor{}).Where("site_id = ?", 1).
		Update("backlog_from", 0).Error; err != nil {
		t.Fatalf("clear backlog: %v", err)
	}
	if n := s.Round(context.Background()); n != 1 {
		t.Fatalf("round after backlog cleared wrote %d bills, want 1（昨日重算）", n)
	}
	db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-08").First(&bill1)
	if bill1.UsageUsd != 4.5 || bill1.LogRows != 5 {
		t.Fatalf("bill1 after late = %+v, want usage 4.5 rows 5", bill1)
	}
}

// 总供应商角色（nasub_portal_master）也是出账主体：角色一旦挂上，其名下
// 用量照常出账，不留静默漏账的口子。
func TestSettlementMasterRoleBilled(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	if err := db.Create(&adminmodels.SysRole{RoleId: 7, RoleName: "总供应商", RoleKey: models.RoleKeyPortalMaster}).Error; err != nil {
		t.Fatalf("seed master role: %v", err)
	}
	if err := db.Create(&adminmodels.SysUser{UserId: 105, Username: "master1", NickName: "总供应商", RoleId: 7, Status: "2"}).Error; err != nil {
		t.Fatalf("seed master user: %v", err)
	}
	day8, _ := billDay(t, "2026-12-08")
	row := models.KeyRequestLog{
		SiteId: 1, LogId: 555, CreatedAt: day8 + 900,
		SupplyKeyId: 1, ChannelRowId: 1, NewapiChannelId: 1,
		OwnerUserId: 105, ModelName: "gpt-4o", Quota: 500000,
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed master log: %v", err)
	}
	s := settlementsSvc(db)
	n, err := s.RunDaily(context.Background(), "2026-12-08", "测试", false)
	if err != nil || n != 4 {
		t.Fatalf("run daily: n=%d err=%v, want 4 bills（含总供应商）", n, err)
	}
	var bill models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 105, "2026-12-08").First(&bill).Error; err != nil {
		t.Fatalf("bill of master: %v", err)
	}
	if bill.UsageUsd != 1.0 || bill.AmountUsd != 0.5 || bill.LogRows != 1 {
		t.Fatalf("master bill = %+v, want usage 1.0 amount 0.5（500000×0.5）", bill)
	}
}

// List / ListForSupplier / Items：过滤、合计与错误口径。
func TestSettlementQueries(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()
	if _, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil {
		t.Fatalf("run daily: %v", err)
	}

	// 全库清单：三张账单（供应商×2 + 子代理×1），合计覆盖全部筛选行
	var page dto.SettlementPage
	if err := s.List(ctx, dto.SettlementGetPageReq{}, &page); err != nil {
		t.Fatalf("list: %v", err)
	}
	if page.Count != 3 || len(page.List) != 3 {
		t.Fatalf("list = %d rows (count %d), want 3", len(page.List), page.Count)
	}
	if page.UsageTotal != 6.5 || page.AmountTotal != 3.1 {
		t.Fatalf("totals = %v/%v, want 6.5/3.1", page.UsageTotal, page.AmountTotal)
	}
	// 行上带供应商列
	if page.List[0].Username == "" || page.List[0].SupplierUserId == 0 || page.List[0].UpdatedAt == 0 {
		t.Fatalf("row = %+v, want supplier columns resolved", page.List[0])
	}

	// 关键字收窄
	if err := s.List(ctx, dto.SettlementGetPageReq{Keyword: "乙"}, &page); err != nil || page.Count != 1 {
		t.Fatalf("keyword filter: count=%d err=%v", page.Count, err)
	}

	// 日期范围收窄（对得上 = 全量；对不上 = 空）
	if err := s.List(ctx, dto.SettlementGetPageReq{Start: "2026-12-08", End: "2026-12-08"}, &page); err != nil || page.Count != 3 {
		t.Fatalf("date filter: count=%d err=%v", page.Count, err)
	}
	if err := s.List(ctx, dto.SettlementGetPageReq{Start: "2026-12-01", End: "2026-12-02"}, &page); err != nil || page.Count != 0 {
		t.Fatalf("date filter miss: count=%d err=%v", page.Count, err)
	}
	// 单端 / 坏格式 / 起止倒挂：人话拒绝
	if err := s.List(ctx, dto.SettlementGetPageReq{Start: "2026-12-08"}, &page); err == nil || !strings.Contains(err.Error(), "两端齐全") {
		t.Fatalf("partial range: err = %v", err)
	}
	if err := s.List(ctx, dto.SettlementGetPageReq{Start: "2026/12/08", End: "2026-12-09"}, &page); err == nil || !strings.Contains(err.Error(), "日期不合法") {
		t.Fatalf("bad format: err = %v", err)
	}
	if err := s.List(ctx, dto.SettlementGetPageReq{Start: "2026-12-09", End: "2026-12-08"}, &page); err == nil || !strings.Contains(err.Error(), "时间范围不合法") {
		t.Fatalf("reversed range: err = %v", err)
	}

	// 单供应商清单
	if err := s.ListForSupplier(ctx, 101, dto.SettlementGetPageReq{}, &page, false); err != nil {
		t.Fatalf("list for supplier: %v", err)
	}
	if page.Count != 1 || page.List[0].UsageUsd != 3.5 || page.AmountTotal != 1.9 {
		t.Fatalf("supplier page = %+v", page)
	}
	if err := s.ListForSupplier(ctx, 424242, dto.SettlementGetPageReq{}, &page, false); err == nil || !strings.Contains(err.Error(), "供应商不存在") {
		t.Fatalf("unknown supplier: err = %v", err)
	}

	// 结算状态过滤（后台「结算」弹窗写死只出未结）：101 的账单结掉后，
	// 未结面清零、已结面恰好那张
	var bills101 []models.SettlementBill
	db.Where("supplier_user_id = ?", 101).Find(&bills101)
	if len(bills101) != 1 {
		t.Fatalf("seed gave %d bills for 101, want 1", len(bills101))
	}
	var order dto.SettlementOrderView
	if err := s.Settle(ctx, 101, []int{bills101[0].Id}, 7.2, 1, "", 104, &order); err != nil {
		t.Fatalf("settle: %v", err)
	}
	unsettled, settled := false, true
	if err := s.ListForSupplier(ctx, 101, dto.SettlementGetPageReq{Settled: &unsettled}, &page, false); err != nil || page.Count != 0 {
		t.Fatalf("unsettled filter: count=%d err=%v, want 0", page.Count, err)
	}
	if err := s.ListForSupplier(ctx, 101, dto.SettlementGetPageReq{Settled: &settled}, &page, false); err != nil || page.Count != 1 || page.List[0].SettlementId != order.Id {
		t.Fatalf("settled filter: count=%d err=%v row=%+v", page.Count, err, page.List)
	}

	// 明细：金额降序、同金额按模型名升序（gpt-4o 与 gpt-4o-mini 都 1.0，
	// 金额序 gpt-4o（1.0）> claude-3（0.8）> mini（0.1）
	var bill models.SettlementBill
	db.Where("supplier_user_id = ?", 101).First(&bill)
	var items []dto.SettlementItemView
	if err := s.Items(ctx, bill.Id, &items); err != nil {
		t.Fatalf("items: %v", err)
	}
	if len(items) != 3 || items[0].ModelName != "gpt-4o" || items[1].ModelName != "claude-3" || items[2].ModelName != "gpt-4o-mini" {
		t.Fatalf("items = %+v, want amount desc (mini last)", items)
	}
	var missing []dto.SettlementItemView
	if err := s.Items(ctx, bill.Id+1000, &missing); err == nil || !strings.Contains(err.Error(), "账单不存在") {
		t.Fatalf("missing bill: err = %v", err)
	}
}

// 工作台面（/nasub/portal/settlements 的服务层）：清单只认调用者（供应商
// 与子代理各自一本账）；明细只能看自己的账单，别人的一律按不存在回。
func TestSettlementPortalScope(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()
	if _, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil {
		t.Fatalf("run daily: %v", err)
	}

	// 子代理的工作台清单：只有自己那张（2.0 / 1.0），合计同口径
	var page dto.SettlementPage
	if err := s.PortalList(ctx, 103, dto.SettlementGetPageReq{}, &page); err != nil {
		t.Fatalf("portal list: %v", err)
	}
	if page.Count != 1 || len(page.List) != 1 || page.List[0].SupplierUserId != 103 ||
		page.List[0].UsageUsd != 2.0 || page.AmountTotal != 1.0 {
		t.Fatalf("portal page = %+v", page)
	}

	// 供应商的工作台清单也只有自己的
	if err := s.PortalList(ctx, 101, dto.SettlementGetPageReq{}, &page); err != nil || page.Count != 1 {
		t.Fatalf("portal list supplier: count=%d err=%v", page.Count, err)
	}

	// 工作台明细：自己的账单可读（101 的三模型账单）
	var bill models.SettlementBill
	db.Where("supplier_user_id = ?", 101).First(&bill)
	var items []dto.SettlementItemView
	if err := s.PortalItems(ctx, 101, bill.Id, &items); err != nil || len(items) != 3 {
		t.Fatalf("portal items own: err=%v items=%d", err, len(items))
	}
	// 别人的账单：按不存在回（子代理 103 读 101 的账单）
	if err := s.PortalItems(ctx, 103, bill.Id, &items); err == nil || !strings.Contains(err.Error(), "账单不存在") {
		t.Fatalf("portal items others: err = %v", err)
	}
	// 不存在的账单同款人话
	if err := s.PortalItems(ctx, 101, bill.Id+1000, &items); err == nil || !strings.Contains(err.Error(), "账单不存在") {
		t.Fatalf("portal items missing: err = %v", err)
	}
}

// 结算全流程：勾选未结账单按汇率落结算单（母表快照 + 关联账单 + 逐模型
// 子表），清单行带结算字段、lastOrder 摘要、结算单视图与修改（汇率改时子
// 表金额重算），重算不动结算归属。
func TestSettlementSettleFlow(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	// 12-07 给 supplier1 再补一天用量（1.0 × 0.5）：两天的账可谈结算
	day7, _ := billDay(t, "2026-12-07")
	row := models.KeyRequestLog{
		SiteId: 1, LogId: 321, CreatedAt: day7 + 100,
		SupplyKeyId: 1, ChannelRowId: 1, NewapiChannelId: 1,
		OwnerUserId: 101, ModelName: "gpt-4o", Quota: 500000,
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed 12-07 log: %v", err)
	}
	s := settlementsSvc(db)
	ctx := context.Background()
	day10, _ := billDay(t, "2026-12-10")
	s.nowf = func() int64 { return day10 + 12*3600 }
	if _, err := s.RunDaily(ctx, "2026-12-07", "定时", false); err != nil {
		t.Fatalf("run 12-07: %v", err)
	}
	if _, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil {
		t.Fatalf("run 12-08: %v", err)
	}
	var bills []models.SettlementBill
	db.Where("supplier_user_id = ?", 101).Order("bill_date ASC").Find(&bills)
	if len(bills) != 2 {
		t.Fatalf("bills = %d, want 2", len(bills))
	}

	// ---- 未结算：行不带结算字段，页无 lastOrder ----
	var page dto.SettlementPage
	if err := s.ListForSupplier(ctx, 101, dto.SettlementGetPageReq{}, &page, false); err != nil {
		t.Fatalf("list: %v", err)
	}
	if page.Count != 2 || len(page.List) != 2 {
		t.Fatalf("page = %d rows (count %d), want 2", len(page.List), page.Count)
	}
	if page.LastOrder != nil {
		t.Fatalf("lastOrder = %+v, want nil（从未结算）", page.LastOrder)
	}
	// 行序 bill_date DESC：首行 12-08（3.5/1.9），次行 12-07（1.0/0.5）
	r8, r7 := page.List[0], page.List[1]
	if r8.BillDate != "2026-12-08" || r7.BillDate != "2026-12-07" {
		t.Fatalf("order = %s, %s, want 12-08 first", r8.BillDate, r7.BillDate)
	}
	if r8.UsageUsd != 3.5 || r8.AmountUsd != 1.9 || r8.Settled || r8.SettlementId != 0 {
		t.Fatalf("12-08 row = %+v, want 3.5/1.9 unsettled", r8)
	}
	if r7.UsageUsd != 1.0 || r7.AmountUsd != 0.5 || r7.Settled {
		t.Fatalf("12-07 row = %+v, want 1.0/0.5 unsettled", r7)
	}

	// ---- 结算两天（汇率 7.2，金额按计算值 17.28）----
	// 子表口径：claude-3 1.0×0.8、gpt-4o 2.5×0.6（加权）、gpt-4o-mini 1.0×0.1
	// （停用行折扣照算）→ Σ(用量×折扣) = 2.4，结算金额 = 7.2 × 2.4 = 17.28
	var order dto.SettlementOrderView
	ids := []int{bills[0].Id, bills[1].Id, bills[1].Id} // 重复 id 去重后照结
	if err := s.Settle(ctx, 101, ids, 7.2, 17.28, "首次结算", 104, &order); err != nil {
		t.Fatalf("settle: %v", err)
	}
	if order.SettledThrough != "2026-12-08" || order.BillCount != 2 || order.SettledUsage != 4.5 {
		t.Fatalf("order master = %+v, want through 12-08 / 2 bills / 4.5", order)
	}
	if order.ExchangeRate != 7.2 || order.Amount != 17.28 || order.Remark != "首次结算" {
		t.Fatalf("order money = %+v, want 7.2 / 17.28", order)
	}
	if order.CreatedByName != "admin" {
		t.Fatalf("order creator = %q, want admin", order.CreatedByName)
	}
	// 关联账单：哪几天的账、各耗多少（升序）
	if len(order.Bills) != 2 || order.Bills[0].BillDate != "2026-12-07" ||
		order.Bills[0].UsageUsd != 1.0 || order.Bills[1].BillDate != "2026-12-08" ||
		order.Bills[1].UsageUsd != 3.5 {
		t.Fatalf("order bills = %+v, want 12-07 (1.0) + 12-08 (3.5)", order.Bills)
	}
	// 子表：金额降序 gpt-4o (2.5×0.6×7.2=10.8) > claude-3 (5.76) > gpt-4o-mini (0.72)
	if len(order.Items) != 3 {
		t.Fatalf("order items = %d, want 3", len(order.Items))
	}
	want := []struct {
		name   string
		usage  float64
		rate   float64
		amount float64
	}{
		{"gpt-4o", 2.5, 0.6, 10.8},
		{"claude-3", 1.0, 0.8, 5.76},
		{"gpt-4o-mini", 1.0, 0.1, 0.72},
	}
	for i := range want {
		got := order.Items[i]
		if got.ModelName != want[i].name || got.UsageUsd != want[i].usage ||
			got.Rate != want[i].rate || got.Amount != want[i].amount {
			t.Fatalf("item[%d] = %+v, want %+v", i, got, want[i])
		}
	}

	// ---- 清单行带结算字段，lastOrder 摘要在位 ----
	if err := s.ListForSupplier(ctx, 101, dto.SettlementGetPageReq{}, &page, false); err != nil {
		t.Fatalf("list after settle: %v", err)
	}
	r8, r7 = page.List[0], page.List[1]
	if !r8.Settled || r8.SettlementId != order.Id || r8.SettlementAmount != 17.28 ||
		r8.ExchangeRate != 7.2 || r8.Remark != "首次结算" || r8.SettledAt == 0 {
		t.Fatalf("12-08 row after settle = %+v", r8)
	}
	if !r7.Settled || r7.SettlementId != order.Id {
		t.Fatalf("12-07 row after settle = %+v", r7)
	}
	if page.LastOrder == nil || page.LastOrder.Id != order.Id ||
		page.LastOrder.Amount != 17.28 || page.LastOrder.CreatedByName != "admin" {
		t.Fatalf("lastOrder = %+v, want order %d by admin", page.LastOrder, order.Id)
	}
	// lastOrder 只填母表（明细走单查）
	if page.LastOrder.Bills != nil || page.LastOrder.Items != nil {
		t.Fatalf("lastOrder carries details: %+v", page.LastOrder)
	}

	// ---- 全库面：supplier1 的行带结算字段 ----
	if err := s.List(ctx, dto.SettlementGetPageReq{}, &page); err != nil {
		t.Fatalf("admin list: %v", err)
	}
	for i := range page.List {
		if page.List[i].SupplierUserId == 101 && (!page.List[i].Settled || page.List[i].SettlementId != order.Id) {
			t.Fatalf("admin row = %+v, want settled into order %d", page.List[i], order.Id)
		}
	}
	if page.LastOrder != nil {
		t.Fatalf("admin page lastOrder should be nil, got %+v", page.LastOrder)
	}

	// ---- 全库面 settled 收窄：已结只回挂单行（101 两张）、未结只回裸账
	// （102/103 的 12-08），合计同口径收窄 ----
	tf, ff := true, false
	if err := s.List(ctx, dto.SettlementGetPageReq{Settled: &tf}, &page); err != nil {
		t.Fatalf("admin list settled: %v", err)
	}
	if page.Count != 2 || len(page.List) != 2 {
		t.Fatalf("settled page = %d rows (count %d), want 2", len(page.List), page.Count)
	}
	for i := range page.List {
		if !page.List[i].Settled || page.List[i].SupplierUserId != 101 {
			t.Fatalf("settled row[%d] = %+v, want supplier1 settled", i, page.List[i])
		}
	}
	if err := s.List(ctx, dto.SettlementGetPageReq{Settled: &ff}, &page); err != nil {
		t.Fatalf("admin list unsettled: %v", err)
	}
	if page.Count != 2 || len(page.List) != 2 {
		t.Fatalf("unsettled page = %d rows (count %d), want 2", len(page.List), page.Count)
	}
	for i := range page.List {
		if page.List[i].Settled || page.List[i].SupplierUserId == 101 {
			t.Fatalf("unsettled row[%d] = %+v, want bare bill of 102/103", i, page.List[i])
		}
	}

	// ---- 工作台面（PortalList 同源）：供应商自己看得到 lastOrder ----
	if err := s.PortalList(ctx, 101, dto.SettlementGetPageReq{}, &page); err != nil {
		t.Fatalf("portal list: %v", err)
	}
	if page.LastOrder == nil || page.LastOrder.SettledThrough != "2026-12-08" || page.LastOrder.CreatedByName != "admin" {
		t.Fatalf("portal lastOrder = %+v, want through 12-08 by admin", page.LastOrder)
	}

	// ---- 结算单视图（Order）：与 Settle 回承同口径 ----
	var view dto.SettlementOrderView
	if err := s.Order(ctx, order.Id, &view); err != nil {
		t.Fatalf("order view: %v", err)
	}
	if view.Id != order.Id || view.Amount != 17.28 || len(view.Bills) != 2 || len(view.Items) != 3 {
		t.Fatalf("order view = %+v", view)
	}
	// 不存在的结算单人话拒绝
	if err := s.Order(ctx, order.Id+1000, &view); err == nil || !strings.Contains(err.Error(), "结算单不存在") {
		t.Fatalf("missing order: err = %v", err)
	}

	// ---- 修改：汇率 8.0（子表金额重算、用量/折扣不动）+ 手改金额 + 备注 ----
	if err := s.UpdateOrder(ctx, order.Id, 8.0, 19.2, "汇率更正，抹零", &view); err != nil {
		t.Fatalf("update order: %v", err)
	}
	if view.ExchangeRate != 8.0 || view.Amount != 19.2 || view.Remark != "汇率更正，抹零" {
		t.Fatalf("updated master = %+v", view)
	}
	// gpt-4o 2.5×0.6×8=12.0、claude-3 6.4、gpt-4o-mini 0.8；Σ=19.2（与手改同值）
	if len(view.Items) != 3 || view.Items[0].Amount != 12.0 || view.Items[1].Amount != 6.4 || view.Items[2].Amount != 0.8 {
		t.Fatalf("updated items = %+v, want 12.0/6.4/0.8", view.Items)
	}
	if view.Items[0].UsageUsd != 2.5 || view.Items[0].Rate != 0.6 {
		t.Fatalf("usage/rate drifted on update: %+v", view.Items[0])
	}
	// 用量快照与关联不动
	if view.SettledUsage != 4.5 || view.BillCount != 2 || len(view.Bills) != 2 {
		t.Fatalf("updated order changed facts: %+v", view)
	}

	// ---- 迟到日志不能改写已结算账单：纠错必须走独立财务调整 ----
	late := models.KeyRequestLog{
		SiteId: 1, LogId: 322, CreatedAt: day7 + 86400 + 100,
		SupplyKeyId: 1, ChannelRowId: 1, NewapiChannelId: 1,
		OwnerUserId: 101, ModelName: "gpt-4o", Quota: 250000,
	}
	if err := db.Create(&late).Error; err != nil {
		t.Fatalf("seed late log: %v", err)
	}
	if _, err := s.RunDaily(ctx, "2026-12-08", "定时", false); !errors.Is(err, errSettlementBillFrozen) {
		t.Fatalf("rerun settled 12-08: %v, want frozen-bill error", err)
	}
	var bill8 models.SettlementBill
	db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-08").First(&bill8)
	if bill8.UsageUsd != 3.5 || bill8.SettlementId != order.Id {
		t.Fatalf("settled bill after late log = %+v, want frozen usage 3.5 in order %d", bill8, order.Id)
	}
	if err := s.Order(ctx, order.Id, &view); err != nil {
		t.Fatalf("order after rerun: %v", err)
	}
	if view.SettledUsage != 4.5 || view.Items[0].UsageUsd != 2.5 {
		t.Fatalf("order drifted after bill rerun: %+v", view)
	}

	// ---- 已结账单不可再结（刷新后重选的口径）----
	var again dto.SettlementOrderView
	if err := s.Settle(ctx, 101, []int{bills[1].Id}, 7.2, 1, "", 104, &again); err == nil ||
		!strings.Contains(err.Error(), "已结算") {
		t.Fatalf("re-settle settled bill: err = %v", err)
	}
}

// 亚分位结算：口径例 0.0042 用量 × 0.5 折扣 × 6.7 汇率 = 0.01407——六位
// 小数量化贯穿出账与结算，亚分位金额不许在任何一段被抹成两位小数。
func TestSettlementSettleSubCent(t *testing.T) {
	db := settlementsDB(t)
	// 种子落在 12-01（本测不出那天的账）；账单日 12-06 只有下面这一行日志
	seedSettlementWorld(t, db, "2026-12-01")
	day6, _ := billDay(t, "2026-12-06")
	row := models.KeyRequestLog{
		SiteId: 1, LogId: 421, CreatedAt: day6 + 100,
		SupplyKeyId: 1, ChannelRowId: 1, NewapiChannelId: 1,
		OwnerUserId: 101, ModelName: "gpt-4o", Quota: 2100, // 2100/500000 = 0.0042 用量
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed sub-cent log: %v", err)
	}
	s := settlementsSvc(db)
	ctx := context.Background()
	if _, err := s.RunDaily(ctx, "2026-12-06", "定时", false); err != nil {
		t.Fatalf("run daily: %v", err)
	}
	var bill models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-06").First(&bill).Error; err != nil {
		t.Fatalf("bill: %v", err)
	}
	if bill.UsageUsd != 0.0042 || bill.AmountUsd != 0.0021 {
		t.Fatalf("bill = %+v, want usage 0.0042 amount 0.0021", bill)
	}
	var order dto.SettlementOrderView
	if err := s.Settle(ctx, 101, []int{bill.Id}, 6.7, 0.01407, "", 104, &order); err != nil {
		t.Fatalf("settle: %v", err)
	}
	if order.Amount != 0.01407 {
		t.Fatalf("order amount = %v, want 0.01407", order.Amount)
	}
	if len(order.Items) != 1 || order.Items[0].UsageUsd != 0.0042 ||
		order.Items[0].Rate != 0.5 || order.Items[0].Amount != 0.01407 {
		t.Fatalf("order items = %+v, want 0.0042×0.5×6.7 = 0.01407", order.Items)
	}
}

// Settle / UpdateOrder 的校验口径：供应商存在性、勾选非空、汇率 > 0、金额
// ≥ 0、备注长度、账单归属与未结约束、并发抢先（影响行数）互斥。
func TestSettlementSettleValidations(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()
	day10, _ := billDay(t, "2026-12-10")
	s.nowf = func() int64 { return day10 + 12*3600 }
	if _, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil {
		t.Fatalf("run: %v", err)
	}
	var bills101, bills102 []models.SettlementBill
	db.Where("supplier_user_id = ?", 101).Find(&bills101)
	db.Where("supplier_user_id = ?", 102).Find(&bills102)
	var out dto.SettlementOrderView

	if err := s.Settle(ctx, 424242, []int{bills101[0].Id}, 7.2, 1, "", 104, &out); err == nil || !strings.Contains(err.Error(), "供应商不存在") {
		t.Fatalf("unknown supplier: err = %v", err)
	}
	if err := s.Settle(ctx, 101, nil, 7.2, 1, "", 104, &out); err == nil || !strings.Contains(err.Error(), "勾选") {
		t.Fatalf("empty selection: err = %v", err)
	}
	if err := s.Settle(ctx, 101, []int{bills101[0].Id}, 0, 1, "", 104, &out); err == nil || !strings.Contains(err.Error(), "汇率") {
		t.Fatalf("zero rate: err = %v", err)
	}
	if err := s.Settle(ctx, 101, []int{bills101[0].Id}, 7.2, -1, "", 104, &out); err == nil || !strings.Contains(err.Error(), "负") {
		t.Fatalf("negative amount: err = %v", err)
	}
	if err := s.Settle(ctx, 101, []int{bills101[0].Id}, 7.2, 1, strings.Repeat("备", 513), 104, &out); err == nil || !strings.Contains(err.Error(), "备注") {
		t.Fatalf("long remark: err = %v", err)
	}
	// 别人的账单：不属于该供应商
	if err := s.Settle(ctx, 101, []int{bills102[0].Id}, 7.2, 1, "", 104, &out); err == nil || !strings.Contains(err.Error(), "不属于") {
		t.Fatalf("foreign bill: err = %v", err)
	}
	// 不存在的账单
	if err := s.Settle(ctx, 101, []int{bills101[0].Id + 1000}, 7.2, 1, "", 104, &out); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("missing bill: err = %v", err)
	}

	// ---- 正常结算一次，之后的修改与重复结算走校验 ----
	if err := s.Settle(ctx, 101, []int{bills101[0].Id}, 7.2, 2.0, "", 104, &out); err != nil {
		t.Fatalf("settle: %v", err)
	}
	// 已结账单再选：拒绝
	if err := s.Settle(ctx, 101, []int{bills101[0].Id}, 7.2, 1, "", 104, &out); err == nil || !strings.Contains(err.Error(), "已结算") {
		t.Fatalf("re-settle: err = %v", err)
	}
	// 并发抢先口径：直改账单 settlement_id 模拟另一结算先回填 → 影响行数
	// 对不上即整体回滚（这里直接断言错误文案）
	db.Model(&models.SettlementBill{}).Where("id = ?", bills102[0].Id).
		Update("settlement_id", 999)
	if err := s.Settle(ctx, 102, []int{bills102[0].Id}, 7.2, 1, "", 104, &out); err == nil || !strings.Contains(err.Error(), "已结算") {
		t.Fatalf("preempted bill: err = %v", err)
	}
	// 修改不存在的结算单
	if err := s.UpdateOrder(ctx, 424242, 7.2, 1, "", &out); err == nil || !strings.Contains(err.Error(), "结算单不存在") {
		t.Fatalf("update missing order: err = %v", err)
	}
	// 修改的参数校验与 Settle 同款
	if err := s.UpdateOrder(ctx, out.Id, 0, 1, "", &out); err == nil || !strings.Contains(err.Error(), "汇率") {
		t.Fatalf("update zero rate: err = %v", err)
	}
	if err := s.UpdateOrder(ctx, out.Id, 7.2, -1, "", &out); err == nil || !strings.Contains(err.Error(), "负") {
		t.Fatalf("update negative amount: err = %v", err)
	}
	if err := s.UpdateOrder(ctx, out.Id, 7.2, 1, strings.Repeat("备", 513), &out); err == nil || !strings.Contains(err.Error(), "备注") {
		t.Fatalf("update long remark: err = %v", err)
	}
}

// 列收紧前的老库 settlement_id 可空、存量行是 NULL：界面按「未结算」显示
// （扫描 NULL→0、LEFT JOIN 挂不上结算单），结算守卫也得认这笔账——NULL
// 同样算未挂结算单，照常落单，不再触发「部分账单刚被别的结算抢先结掉了」
// 的整体回滚（线上踩过：那批 NULL 行谁都结不掉）。1860000000000 负责把列
// 收紧，这里守的是守卫语义本身。
func TestSettlementSettleNullSettlementId(t *testing.T) {
	db := settlementsDB(t)
	s := settlementsSvc(db)
	ctx := context.Background()
	if err := db.Create(&adminmodels.SysUser{UserId: 101, Username: "supplier1", NickName: "甲供应商", RoleId: 5, Status: "2"}).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	bill := models.SettlementBill{SupplierUserId: 101, BillDate: "2026-12-08", UsageUsd: 3.5, AmountUsd: 2.8, LogRows: 7}
	if err := db.Create(&bill).Error; err != nil {
		t.Fatalf("seed bill: %v", err)
	}
	// 打回老形态：sqlite 不支持改列，换原生 DDL 重建——列与模型同名同型，
	// 唯独 settlement_id 可空（1854000000000 给存量表补列后的形状），NULL 行
	// 就能落进去。
	if err := db.Exec(`DROP TABLE nasub_settlement_bill`).Error; err != nil {
		t.Fatalf("drop migrated table: %v", err)
	}
	if err := db.Exec(`CREATE TABLE nasub_settlement_bill (
		id integer PRIMARY KEY AUTOINCREMENT,
		supplier_user_id bigint,
		bill_date text,
		usage_usd decimal(18,6),
		amount_usd decimal(18,6),
		log_rows bigint,
		generated_name text,
		rate_snapshot text,
		settlement_id bigint,
		created_at datetime,
		updated_at datetime,
		deleted_at bigint
	)`).Error; err != nil {
		t.Fatalf("rebuild legacy table: %v", err)
	}
	legacy := bill
	legacy.Id = bill.Id
	if err := db.Create(&legacy).Error; err != nil {
		t.Fatalf("reseed legacy bill: %v", err)
	}
	if err := db.Exec(`UPDATE nasub_settlement_bill SET settlement_id = NULL`).Error; err != nil {
		t.Fatalf("null out settlement_id: %v", err)
	}

	var order dto.SettlementOrderView
	if err := s.Settle(ctx, 101, []int{bill.Id}, 6.7, 11.73, "NULL 行补结", 104, &order); err != nil {
		t.Fatalf("settle NULL row: %v", err)
	}
	if order.BillCount != 1 || order.SettledUsage != 3.5 || order.Amount != 11.73 {
		t.Fatalf("order master = %+v, want 1 bill / 3.5 / 11.73", order)
	}
	// 回填落上：NULL 行挂进了结算单
	var back models.SettlementBill
	if err := db.First(&back, "id = ?", bill.Id).Error; err != nil {
		t.Fatalf("reload bill: %v", err)
	}
	if back.SettlementId != order.Id {
		t.Fatalf("bill settlement_id = %d, want order %d", back.SettlementId, order.Id)
	}
	// 结过的账单再选：人话拒绝（NULL→单号之后走常规已结路径）
	if err := s.Settle(ctx, 101, []int{bill.Id}, 6.7, 11.73, "", 104, &order); err == nil || !strings.Contains(err.Error(), "已结算") {
		t.Fatalf("re-settle: err = %v", err)
	}
}

// 折扣快照：已出账单的单价冻在出账时点——折扣编辑不追溯（数据没变时重
// 算不动账）；迟到日志只增金额不改单价、全新模型按当前规则并进快照；显
// 式 reprice 才按当前规则重算单价并刷新快照。
func TestSettlementRateSnapshot(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()
	if _, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil {
		t.Fatalf("first run: %v", err)
	}
	var bill models.SettlementBill
	if err := db.Where("supplier_user_id = ?", 101).First(&bill).Error; err != nil {
		t.Fatalf("bill: %v", err)
	}
	if bill.AmountUsd != 1.9 {
		t.Fatalf("amount = %v, want 1.9", bill.AmountUsd)
	}
	// 快照落在账上：supplier1 的四个键（含停用行折扣的 gpt-4o-mini 与 site2
	// 的无规则面值——后来才配的规则不追溯这两类）
	rates := parseRates(bill.RateSnapshot)
	if rates == nil || len(rates) != 4 ||
		rates["1:openai:gpt-4o"] != 0.5 || rates["1:openai:gpt-4o-mini"] != 0.1 ||
		rates["1:openai:claude-3"] != 0.8 || rates["2:openai:gpt-4o"] != 1 {
		t.Fatalf("snapshot = %v (len %d), want 4 keys with frozen prices", rates, len(rates))
	}

	// 改折扣：gpt-4o 0.5 → 0.1；「后来才有」的 new-model 配 0.3
	if err := db.Model(&models.SitePushRule{}).Where("id = ?", 1).Update("models",
		`[{"model":"gpt-4o","rate":0.1,"enabled":true},{"model":"gpt-4o-mini","rate":0.1,"enabled":false},`+
			`{"model":"claude-3","rate":0.8,"enabled":true},{"model":"new-model","rate":0.3,"enabled":true}]`).Error; err != nil {
		t.Fatalf("edit rule: %v", err)
	}
	// 折扣改了但数据没变：重算一张都不写（单价沿用快照，金额不动）
	if n, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil || n != 0 {
		t.Fatalf("re-run after rate edit: n=%d err=%v, want 0 writes（折扣不追溯）", n, err)
	}

	// 迟到日志：已有模型 gpt-4o 一笔（按快照价 0.5）+ 全新模型 new-model
	// 一笔（快照没有，按当前规则 0.3）
	day8, _ := billDay(t, "2026-12-08")
	for _, tc := range []struct {
		logId int64
		model string
	}{{900, "gpt-4o"}, {901, "new-model"}} {
		row := models.KeyRequestLog{
			SiteId: 1, LogId: tc.logId, CreatedAt: day8 + 800,
			SupplyKeyId: 1, ChannelRowId: 1, NewapiChannelId: 1,
			OwnerUserId: 101, ModelName: tc.model, Quota: 500000,
		}
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("seed late %s: %v", tc.model, err)
		}
	}
	if n, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil || n != 1 {
		t.Fatalf("re-run with late logs: n=%d err=%v, want 1", n, err)
	}
	if err := db.Where("supplier_user_id = ?", 101).First(&bill).Error; err != nil {
		t.Fatalf("bill after late: %v", err)
	}
	// 金额 = 1.9 + 1.0×0.5（快照价）+ 1.0×0.3（新模型当前价）= 2.7
	if bill.AmountUsd != 2.7 || bill.UsageUsd != 5.5 {
		t.Fatalf("bill after late = %+v, want usage 5.5 amount 2.7", bill)
	}
	rates = parseRates(bill.RateSnapshot)
	if rates == nil || len(rates) != 5 || rates["1:openai:gpt-4o"] != 0.5 || rates["1:openai:new-model"] != 0.3 {
		t.Fatalf("snapshot after late = %v (len %d), want 5 keys（旧键 0.5 不动、新键 0.3 并入）", rates, len(rates))
	}

	// 显式 reprice：按当前折扣链重算单价。site1 的 gpt-4o 2.0×0.1 + mini
	// 1.0×0.1（停用行折扣照算）+ claude-3 0.8 + new-model 0.3 + site2 的
	// gpt-4o 0.5×1（无规则面值）= 1.9；同日 103 的 gpt-4o 也改按 0.1
	// （1.0 → 0.2）
	if n, err := s.RunDaily(ctx, "2026-12-08", "重算", true); err != nil || n != 2 {
		t.Fatalf("reprice: n=%d err=%v, want 2（101 与 103 的单价都变了）", n, err)
	}
	if err := db.Where("supplier_user_id = ?", 101).First(&bill).Error; err != nil {
		t.Fatalf("bill after reprice: %v", err)
	}
	if bill.AmountUsd != 1.9 {
		t.Fatalf("reprice bill = %+v, want amount 1.9", bill)
	}
	rates = parseRates(bill.RateSnapshot)
	if rates == nil || rates["1:openai:gpt-4o"] != 0.1 {
		t.Fatalf("reprice snapshot = %v, want gpt-4o 0.1（快照刷新）", rates)
	}
	var bill3 models.SettlementBill
	if err := db.Where("supplier_user_id = ?", 103).First(&bill3).Error; err != nil {
		t.Fatalf("bill3: %v", err)
	}
	if bill3.AmountUsd != 0.2 {
		t.Fatalf("reprice bill3 = %+v, want amount 0.2（2.0×0.1）", bill3)
	}
}

// stat 对账读数：本地按渠道合计 vs 站点 /api/log/stat 合计——一致落 ok；
// 漏抄落 diff（落痕不改账，重算窗自愈）；问不到落 error（非差异）；日志
// 游标未收全整日让路落 deferred、收全后翻正；ok/diff 六小时节流（error/
// deferred 每轮重试）。
func TestSettlementReconcile(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()
	day8, day9 := billDay(t, "2026-12-08")
	s.nowf = func() int64 { return day9 + 12*3600 }

	// 站点渠道对齐种子日志的 newapi_channel_id（种子日志的渠道号=密钥号，
	// key 1 在两站都有渠道）：site1 有渠道 1/3/4，site2 有渠道 1/2。本地
	// 12-08 渠道合计：site1 的 1=1500000（3×500000）、3=1000000、4=1000000；
	// site2 的 1=250000、2=500000。游标先推过日终（就绪闸门放行）。
	chanRows := []struct{ key, site, ch int }{
		{1, 1, 1}, {3, 1, 3}, {4, 1, 4}, {1, 2, 1}, {2, 2, 2},
	}
	for i, c := range chanRows {
		chanId := c.ch
		if err := db.Create(&models.SupplyKeyChannel{
			Model: commonmodels.Model{Id: i + 1}, SupplyKeyId: c.key, SiteId: c.site,
			NewapiChannelId: &chanId, State: "created",
		}).Error; err != nil {
			t.Fatalf("seed channel %d: %v", c.ch, err)
		}
	}
	for _, siteId := range []int64{1, 2} {
		if err := db.Create(&models.KeyLogCursor{
			SiteId: siteId, CursorAt: day9 + 1800, LastRunAt: day9,
		}).Error; err != nil {
			t.Fatalf("seed cursor %d: %v", siteId, err)
		}
	}

	// stat 注入：只有 12-08 窗口有量（12-07 两边都是零）；按 (站点, 渠道)
	// 答数，mode 换形态。
	calls := 0
	mode := "match"
	s.statQuota = func(_ context.Context, site *models.Site, channelID int, start, _ int64) (int64, error) {
		calls++
		if start != day8 {
			return 0, nil // 12-07：两边同零
		}
		switch mode {
		case "error":
			return 0, errors.New("站点不可达")
		case "diff":
			if site.Id == 1 && channelID == 1 {
				return 1600000, nil // 本地 1500000：漏抄 100000 的形态
			}
		}
		if site.Id == 1 {
			return map[int]int64{1: 1500000, 3: 1000000, 4: 1000000}[channelID], nil
		}
		return map[int]int64{1: 250000, 2: 500000}[channelID], nil
	}

	// ---- 一致：两站点 ok，账单照出 ----
	if n := s.Round(ctx); n != 3 {
		t.Fatalf("round wrote %d bills, want 3", n)
	}
	var rec []models.SettlementReconcile
	db.Where("bill_date = ? AND site_id = ?", "2026-12-08", 1).Order("site_id ASC").Find(&rec)
	if len(rec) != 1 || rec[0].Status != models.SettleReconcileOK ||
		rec[0].LocalQuota != 3500000 || rec[0].RemoteQuota != 3500000 {
		t.Fatalf("site1 reconcile = %+v, want ok with 3500000/3500000", rec)
	}
	var rec2 models.SettlementReconcile
	db.Where("bill_date = ? AND site_id = ?", "2026-12-08", 2).First(&rec2)
	if rec2.Status != models.SettleReconcileOK || rec2.LocalQuota != 750000 {
		t.Fatalf("site2 reconcile = %+v, want ok 750000", rec2)
	}
	// stat 调用数：两个重算日（12-07+12-08）×（site1 三渠道 + site2 一渠道）
	if calls != 10 {
		t.Fatalf("stat calls = %d, want 10（两重算日 × 5 渠道问询）", calls)
	}
	// 清单仍可读（对账读数在 reconcile 表，不再上账单行）
	var page dto.SettlementPage
	if err := s.List(ctx, dto.SettlementGetPageReq{}, &page); err != nil {
		t.Fatalf("list: %v", err)
	}

	// ---- 节流：数据没变再跑一轮，ok 读数六小时内不重问 ----
	if n := s.Round(ctx); n != 0 {
		t.Fatalf("second round wrote %d, want 0", n)
	}
	if calls != 10 {
		t.Fatalf("stat calls after throttle round = %d, want 10（节流不重问）", calls)
	}

	// ---- diff：读数过期后站点说渠道 1 有 1600000——落 diff、账单不动 ----
	mode = "diff"
	db.Model(&models.SettlementReconcile{}).Where("bill_date = ?", "2026-12-08").
		Update("checked_at", day9-7*3600) // 读数过期，模拟下一轮
	if n := s.Round(ctx); n != 0 {
		t.Fatalf("diff round wrote %d bills, want 0（diff 落痕不改账）", n)
	}
	var rec1 models.SettlementReconcile
	db.Where("bill_date = ? AND site_id = ?", "2026-12-08", 1).First(&rec1)
	if rec1.Status != models.SettleReconcileDiff || rec1.LocalQuota != 3500000 || rec1.RemoteQuota != 3600000 {
		t.Fatalf("diff row = %+v, want diff 3500000 vs 3600000", rec1)
	}
	if calls != 15 { // 12-08 两站点重问 5 渠道，12-07 ok 新鲜跳过
		t.Fatalf("stat calls after diff round = %d, want 15（12-08 两站点重问 5 渠道，12-07 ok 新鲜跳过）", calls)
	}
	var bill models.SettlementBill
	db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-08").First(&bill)
	if bill.AmountUsd != 1.9 {
		t.Fatalf("bill after diff = %+v, want amount 1.9（对账不改账）", bill)
	}

	// ---- error：站点问不到——非差异不误报；首渠道失败即收口（error 行）----
	mode = "error"
	db.Model(&models.SettlementReconcile{}).Where("bill_date = ?", "2026-12-08").
		Update("checked_at", day9-7*3600)
	if n := s.Round(ctx); n != 0 {
		t.Fatalf("error round wrote %d, want 0", n)
	}
	db.Where("bill_date = ? AND site_id = ?", "2026-12-08", 1).First(&rec1)
	if rec1.Status != models.SettleReconcileError {
		t.Fatalf("error row = %+v, want error", rec1)
	}
	if calls != 17 { // 每站点首渠道失败即回（1+1）
		t.Fatalf("stat calls after error round = %d, want 17（每站点首渠道失败即回）", calls)
	}

	// ---- deferred：site1 游标掉到日内——12-08 整日让路，site1 落 deferred
	// ----（12-07 游标仍过其日终，不受牵连）
	if err := db.Model(&models.KeyLogCursor{}).Where("site_id = ?", 1).
		Update("cursor_at", day8+3600).Error; err != nil {
		t.Fatalf("lag cursor: %v", err)
	}
	if n := s.Round(ctx); n != 0 {
		t.Fatalf("deferred round wrote %d, want 0", n)
	}
	db.Where("bill_date = ? AND site_id = ?", "2026-12-08", 1).First(&rec1)
	if rec1.Status != models.SettleReconcileDeferred {
		t.Fatalf("deferred row = %+v, want deferred", rec1)
	}
	if calls != 17 { // 让路不问站点
		t.Fatalf("stat calls after deferred round = %d, want 17（每站点首渠道失败即回）", calls)
	}

	// ---- 翻正：游标收全 + 答数一致——deferred/error 行下一轮重问变 ok ----
	mode = "match"
	if err := db.Model(&models.KeyLogCursor{}).Where("site_id = ?", 1).
		Update("cursor_at", day9+1800).Error; err != nil {
		t.Fatalf("catch up cursor: %v", err)
	}
	if n := s.Round(ctx); n != 0 {
		t.Fatalf("final round wrote %d, want 0", n)
	}
	db.Where("bill_date = ? AND site_id = ?", "2026-12-08", 1).First(&rec1)
	if rec1.Status != models.SettleReconcileOK || rec1.LocalQuota != 3500000 || rec1.RemoteQuota != 3500000 {
		t.Fatalf("recovered row = %+v, want ok 3500000/3500000", rec1)
	}
	if calls != 22 { // deferred/error 行不受节流：site1 三渠道 + site2 两渠道
		t.Fatalf("stat calls after recovery = %d, want 18", calls)
	}
}

// 折扣快照损坏时普通重算 fail-closed；显式 reprice 才能按当前规则恢复。
func TestSettlementRateSnapshotCorrupt(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()
	if _, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil {
		t.Fatalf("first run: %v", err)
	}
	// 快照写成坏 JSON，同时把规则改掉——若快照被当作可用，金额不动；按
	// 「无快照走当前规则」则金额随新规则改写
	if err := db.Model(&models.SettlementBill{}).Where("supplier_user_id = ?", 101).
		Update("rate_snapshot", `{"1:openai:gpt-4o":0.5`).Error; err != nil {
		t.Fatalf("corrupt snapshot: %v", err)
	}
	if err := db.Model(&models.SitePushRule{}).Where("id = ?", 1).Update("models",
		`[{"model":"gpt-4o","rate":0.1,"enabled":true},{"model":"gpt-4o-mini","rate":0.1,"enabled":false},`+
			`{"model":"claude-3","rate":0.8,"enabled":true}]`).Error; err != nil {
		t.Fatalf("edit rule: %v", err)
	}
	if _, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err == nil {
		t.Fatal("re-run with corrupt snapshot succeeded; it could silently reprice the bill")
	}
	var bill models.SettlementBill
	db.Where("supplier_user_id = ?", 101).First(&bill)
	if bill.AmountUsd != 1.9 || bill.RateSnapshot != `{"1:openai:gpt-4o":0.5` {
		t.Fatalf("failed recompute changed bill: %+v, want the original amount and corrupt snapshot", bill)
	}
	// 显式重价绕过历史快照，按当前规则重算并覆盖损坏值。
	if n, err := s.RunDaily(ctx, "2026-12-08", "手动修复", true); err != nil || n != 2 {
		t.Fatalf("explicit reprice: n=%d err=%v, want the two repriced bills", n, err)
	}
	db.Where("supplier_user_id = ?", 101).First(&bill)
	if bill.AmountUsd != 1.5 {
		t.Fatalf("repriced amount = %v, want 1.5", bill.AmountUsd)
	}
	if rates := parseRates(bill.RateSnapshot); rates == nil || rates["1:openai:gpt-4o"] != 0.1 {
		t.Fatalf("snapshot after explicit repair = %v, want gpt-4o 0.1", rates)
	}
}

// 结算折扣链：用户折扣分组（档案绑定、组启用）> 推送规则（行启停不参
// 与）> 面值。组跨站点生效（键是分类+模型，不带站点维）；组停用整组退
// 场落回规则链；组内查不到的模型落下一级；Rate 0（免结算）是合法值。
func TestSettlementDiscountGroupPriority(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()

	// 组 1（启用）绑 supplier1：gpt-4o 0.3（压过规则 0.5 与 site2 面值）；
	// gpt-4o-mini / claude-3 无组条目——分别落规则停用行 0.1 与启用行 0.8
	if err := db.Create(&models.DiscountGroup{Model: commonmodels.Model{Id: 1}, Name: "优先组", Enabled: true}).Error; err != nil {
		t.Fatalf("seed group: %v", err)
	}
	if err := db.Create(&models.DiscountGroupItem{Model: commonmodels.Model{Id: 1},
		GroupId: 1, ChannelType: "openai", Name: "gpt-4o", Rate: 0.3}).Error; err != nil {
		t.Fatalf("seed group item: %v", err)
	}
	if err := db.Model(&models.PortalProfile{}).Where("user_id = ?", 101).
		Update("discount_group_id", 1).Error; err != nil {
		t.Fatalf("bind group: %v", err)
	}

	if n, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil || n != 3 {
		t.Fatalf("run daily: n=%d err=%v, want 3", n, err)
	}
	var bill models.SettlementBill
	if err := db.Where("supplier_user_id = ?", 101).First(&bill).Error; err != nil {
		t.Fatalf("bill: %v", err)
	}
	// gpt-4o (1.0+0.5)×0.3=0.45（组价跨站点）+ mini 1.0×0.1（组无条目→规则
	// 停用行）+ claude-3 1.0×0.8（组无条目→规则）= 1.35；supplier2/103 无组
	// 走规则链（0.2 / 1.0）
	if bill.AmountUsd != 1.35 || bill.UsageUsd != 3.5 {
		t.Fatalf("bill with group = %+v, want usage 3.5 amount 1.35", bill)
	}
	rates := parseRates(bill.RateSnapshot)
	if rates == nil || rates["1:openai:gpt-4o"] != 0.3 || rates["1:openai:gpt-4o-mini"] != 0.1 {
		t.Fatalf("snapshot = %v, want 组价 0.3 / 规则停用行 0.1", rates)
	}
	var bill2 models.SettlementBill
	if err := db.Where("supplier_user_id = ?", 102).First(&bill2).Error; err != nil || bill2.AmountUsd != 0.2 {
		t.Fatalf("bill2（无组走规则）= %+v err=%v, want amount 0.2", bill2, err)
	}

	// 组停用：整组退场，101 落回规则链（0.5/0.1/0.8 → 1.9）。账单已带着组
	// 价快照——折扣不追溯，这里显式 reprice 才按新链重算
	if err := db.Model(&models.DiscountGroup{}).Where("id = ?", 1).Update("enabled", false).Error; err != nil {
		t.Fatalf("disable group: %v", err)
	}
	if n, err := s.RunDaily(ctx, "2026-12-08", "定时", true); err != nil || n != 1 {
		t.Fatalf("reprice after disable: n=%d err=%v, want 1（101 改写）", n, err)
	}
	db.Where("supplier_user_id = ?", 101).First(&bill)
	if bill.AmountUsd != 1.9 {
		t.Fatalf("bill after disable = %+v, want amount 1.9（落回规则链）", bill)
	}
	rates = parseRates(bill.RateSnapshot)
	if rates == nil || rates["1:openai:gpt-4o"] != 0.5 {
		t.Fatalf("snapshot after disable = %v, want gpt-4o 回落规则价 0.5", rates)
	}

	// 组重启用 + gpt-4o 折扣 0（免结算，合法值）：再 reprice，gpt-4o 金额归零
	if err := db.Model(&models.DiscountGroup{}).Where("id = ?", 1).Update("enabled", true).Error; err != nil {
		t.Fatalf("enable group: %v", err)
	}
	if err := db.Model(&models.DiscountGroupItem{}).Where("group_id = ? AND model = ?", 1, "gpt-4o").
		Update("rate", 0).Error; err != nil {
		t.Fatalf("zero rate: %v", err)
	}
	if n, err := s.RunDaily(ctx, "2026-12-08", "定时", true); err != nil || n != 1 {
		t.Fatalf("reprice after zero rate: n=%d err=%v, want 1", n, err)
	}
	db.Where("supplier_user_id = ?", 101).First(&bill)
	if bill.AmountUsd != 0.9 {
		t.Fatalf("bill after zero rate = %+v, want amount 0.9（gpt-4o 免结算）", bill)
	}
	var items []models.SettlementBillItem
	db.Where("bill_id = ?", bill.Id).Order("model_name ASC").Find(&items)
	for _, it := range items {
		if it.ModelName == "gpt-4o" && (it.Rate != 0 || it.AmountUsd != 0) {
			t.Fatalf("gpt-4o item = %+v, want rate 0 amount 0（免结算）", it)
		}
	}
}

// 子供应商并入：子账号（portal_sub / LevelSub，create_by=创建者）的消耗
// 不单独出账——按 (站点, 分类, 模型) 合并进创建者的账单（行数也归并）；
// 子账号自己无账单。折扣按消耗者自己的档案分组算价（无绑定 → 规则链 →
// 面值）。创建者不可出账（平台号）的子账号保持自账——宁多算不丢账。
func TestSettlementSubMergeIntoSupplier(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")

	// 子账号 105：portal_sub / LevelSub、create_by=101——消耗并入 supplier1
	if err := db.Create(&adminmodels.SysUser{UserId: 105, Username: "sub105", RoleId: 6, Status: "2"}).Error; err != nil {
		t.Fatalf("seed sub105: %v", err)
	}
	if err := db.Create(&models.PortalProfile{UserId: 105, Level: models.LevelSub}).Error; err != nil {
		t.Fatalf("seed sub105 profile: %v", err)
	}
	if err := db.Model(&adminmodels.SysUser{}).Where("user_id = ?", 105).Update("create_by", 101).Error; err != nil {
		t.Fatalf("bind creator: %v", err)
	}
	// 子账号 106：挂在平台号 104 名下（创建者不可出账）——保持自账
	if err := db.Create(&adminmodels.SysUser{UserId: 106, Username: "sub106", RoleId: 6, Status: "2"}).Error; err != nil {
		t.Fatalf("seed sub106: %v", err)
	}
	if err := db.Create(&models.PortalProfile{UserId: 106, Level: models.LevelSub}).Error; err != nil {
		t.Fatalf("seed sub106 profile: %v", err)
	}
	if err := db.Model(&adminmodels.SysUser{}).Where("user_id = ?", 106).Update("create_by", 104).Error; err != nil {
		t.Fatalf("bind creator 106: %v", err)
	}
	// 子账号的密钥与渠道行（rows 聚合按 supply_key 取渠道分类，缺行会掉面值）
	keys := []models.SupplyKey{
		{Model: commonmodels.Model{Id: 5}, OwnerUserId: 105, ChannelType: "openai", Label: "sub105-batch", SubmitId: "seed-105"},
		{Model: commonmodels.Model{Id: 6}, OwnerUserId: 106, ChannelType: "openai", Label: "sub106-batch", SubmitId: "seed-106"},
	}
	for i := range keys {
		if err := db.Create(&keys[i]).Error; err != nil {
			t.Fatalf("seed key %d: %v", keys[i].Id, err)
		}
	}

	dayStart, _ := billDay(t, "2026-12-08")
	log := func(logId int64, keyId, owner int, quota int64) {
		row := models.KeyRequestLog{
			SiteId: 1, LogId: logId, CreatedAt: dayStart + 800,
			SupplyKeyId: keyId, ChannelRowId: keyId, NewapiChannelId: keyId,
			OwnerUserId: owner, ModelName: "gpt-4o", Quota: quota,
		}
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("seed log %d: %v", logId, err)
		}
	}
	log(501, 5, 105, 1000000) // 105: 2.0 用量 × 0.5 = 1.0 → 并入 101
	log(502, 6, 106, 500000)  // 106: 1.0 用量 × 0.5 = 0.5 → 自账

	// 旧口径遗物：子账号的未结账单（12-08，清场目标）与已结账单（12-09，
	// 结算时点的财务事实，保留；两天各一张避开 (供应商, 账单日) 唯一键）
	staleBills := []models.SettlementBill{
		{SupplierUserId: 105, BillDate: "2026-12-08", UsageUsd: 2.0, AmountUsd: 1.0, LogRows: 1},
		{SupplierUserId: 105, BillDate: "2026-12-09", UsageUsd: 9, AmountUsd: 9, LogRows: 9,
			SettlementId: 88},
		{SupplierUserId: 106, BillDate: "2026-12-08", UsageUsd: 1.0, AmountUsd: 0.5, LogRows: 1},
	}
	for i := range staleBills {
		if err := db.Create(&staleBills[i]).Error; err != nil {
			t.Fatalf("seed stale bill %d: %v", i, err)
		}
	}

	s := settlementsSvc(db)
	n, err := s.RunDaily(context.Background(), "2026-12-08", "测试", false)
	if err != nil || n != 4 {
		t.Fatalf("run daily: n=%d err=%v, want 4 bills（101 合并 / 102 / 103 遗留自账 / 106 自账）", n, err)
	}
	// 12-09 也过一遍重算：清场只删未结，已结账单（挂在结算单 88 上）保留
	if _, err := s.RunDaily(context.Background(), "2026-12-09", "测试", false); err != nil {
		t.Fatalf("run 12-09: %v", err)
	}

	// 归并清场：105 的未结旧账（幽灵）被清掉；已结的是财务事实，保留
	var staleGone, staleKept int64
	db.Model(&models.SettlementBill{}).Where("supplier_user_id = 105 AND settlement_id = 0").Count(&staleGone)
	db.Model(&models.SettlementBill{}).Where("supplier_user_id = 105 AND settlement_id = 88").Count(&staleKept)
	if staleGone != 0 || staleKept != 1 {
		t.Fatalf("stale sub bills: unsettled=%d settled=%d, want 0/1（清幽灵留事实）", staleGone, staleKept)
	}

	var bill101 models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 101, "2026-12-08").First(&bill101).Error; err != nil {
		t.Fatalf("bill101: %v", err)
	}
	// 合并后：usage 3.5+2.0=5.5、amount 1.9+1.0=2.9、rows 4+1=5
	if bill101.UsageUsd != 5.5 || bill101.AmountUsd != 2.9 || bill101.LogRows != 5 {
		t.Fatalf("bill101 = %+v, want usage 5.5 amount 2.9 rows 5（含子账号消耗）", bill101)
	}
	var items []models.SettlementBillItem
	db.Where("bill_id = ?", bill101.Id).Order("model_name ASC").Find(&items)
	byName := map[string]models.SettlementBillItem{}
	for _, it := range items {
		byName[it.ModelName] = it
	}
	// gpt-4o 合并口径：usage 1.5+2.0=3.5、amount 1.0+1.0=2.0
	if it := byName["gpt-4o"]; it.UsageUsd != 3.5 || it.AmountUsd != 2.0 {
		t.Fatalf("gpt-4o item = %+v, want usage 3.5 amount 2.0（合并子账号）", it)
	}

	// 子账号不出新账：105 名下只剩那张已结旧账（12-09，保留的财务事实），
	// 重算没有给它出过任何新账
	var bill105New int64
	db.Model(&models.SettlementBill{}).Where("supplier_user_id = 105 AND settlement_id = 0").Count(&bill105New)
	if bill105New != 0 {
		t.Fatalf("sub105 unsettled bills = %d, want 0（子账号不出账）", bill105New)
	}

	var bill106 models.SettlementBill
	if err := db.Where("supplier_user_id = ? AND bill_date = ?", 106, "2026-12-08").First(&bill106).Error; err != nil {
		t.Fatalf("bill106: %v", err)
	}
	if bill106.AmountUsd != 0.5 {
		t.Fatalf("bill106 = %+v, want amount 0.5（创建者不可出账 → 自账兜底）", bill106)
	}
}

// RunDaily 的日期口径：坏日期人话拒绝，账上零行。
func TestSettlementRunDailyBadDate(t *testing.T) {
	db := settlementsDB(t)
	s := settlementsSvc(db)
	if _, err := s.RunDaily(context.Background(), "2026/12/08", "测试", false); err == nil {
		t.Fatalf("bad date accepted")
	}
	var bills int64
	db.Model(&models.SettlementBill{}).Count(&bills)
	if bills != 0 {
		t.Fatalf("bills = %d, want 0", bills)
	}
}

// 结算单清单（后台「结算记录」页与供应商结算弹窗「结算日志」同源）：只
// 显示已结算的数据（每行一次结算动作）；过滤口径（供应商关键字 / 结算到
// 哪天范围 / 供应商收窄）与合计、行序（id DESC）各守一条。
func TestSettlementListOrders(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()
	day10, _ := billDay(t, "2026-12-10")
	s.nowf = func() int64 { return day10 + 12*3600 }
	if _, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil {
		t.Fatalf("run: %v", err)
	}
	// 两家各结一单（先后落库：supplier1 先、supplier2 后 → id DESC 后者排前）
	var o1, o2 dto.SettlementOrderView
	if err := s.Settle(ctx, 101, []int{1}, 7.2, 2.016, "首单", 104, &o1); err != nil {
		t.Fatalf("settle 101: %v", err)
	}
	if err := s.Settle(ctx, 102, []int{2}, 7.0, 0.14, "二号单", 104, &o2); err != nil {
		t.Fatalf("settle 102: %v", err)
	}

	var page dto.SettlementOrderPage
	if err := s.ListOrders(ctx, dto.SettlementOrderGetPageReq{}, &page); err != nil {
		t.Fatalf("list orders: %v", err)
	}
	if page.Count != 2 || len(page.List) != 2 {
		t.Fatalf("page = %d rows (count %d), want 2", len(page.List), page.Count)
	}
	// 行是母表口径（明细走单查）+ 最近落库排前
	if page.List[0].Id != o2.Id || page.List[1].Id != o1.Id {
		t.Fatalf("order = [%d, %d], want latest first", page.List[0].Id, page.List[1].Id)
	}
	if page.List[1].Bills != nil || page.List[1].Items != nil {
		t.Fatalf("list rows carry details: %+v", page.List[1])
	}
	// 供应商列与母表口径齐；合计覆盖全部筛选行（Σ用量/Σ金额）
	first := page.List[0]
	if first.Username != "supplier2" || first.NickName != "乙供应商" || first.CreatedByName != "admin" {
		t.Fatalf("row = %+v, want supplier2/乙供应商 by admin", first)
	}
	if page.List[1].Username != "supplier1" || page.List[1].Remark != "首单" {
		t.Fatalf("row = %+v", page.List[1])
	}
	if page.UsageTotal != 4.5 || page.AmountTotal != 2.156 {
		t.Fatalf("totals = %v/%v, want 4.5/2.156", page.UsageTotal, page.AmountTotal)
	}

	// 关键字收窄（用户名/昵称）
	if err := s.ListOrders(ctx, dto.SettlementOrderGetPageReq{Keyword: "甲供应商"}, &page); err != nil {
		t.Fatalf("keyword list: %v", err)
	}
	if page.Count != 1 || page.List[0].Id != o1.Id {
		t.Fatalf("keyword page = %d rows, want o1 only", page.Count)
	}

	// 供应商收窄（结算日志口径）
	if err := s.ListOrders(ctx, dto.SettlementOrderGetPageReq{SupplierUserId: 102}, &page); err != nil {
		t.Fatalf("supplier list: %v", err)
	}
	if page.Count != 1 || page.List[0].Id != o2.Id {
		t.Fatalf("supplier page = %d rows, want o2 only", page.Count)
	}

	// 结算到哪天范围（含端点）：只有 12-08 一天的单
	if err := s.ListOrders(ctx, dto.SettlementOrderGetPageReq{Start: "2026-12-01", End: "2026-12-07"}, &page); err != nil {
		t.Fatalf("range list: %v", err)
	}
	if page.Count != 0 {
		t.Fatalf("early range = %d rows, want 0", page.Count)
	}
	if err := s.ListOrders(ctx, dto.SettlementOrderGetPageReq{Start: "2026-12-08", End: "2026-12-08"}, &page); err != nil {
		t.Fatalf("range list: %v", err)
	}
	if page.Count != 2 {
		t.Fatalf("hit range = %d rows, want 2", page.Count)
	}

	// 没结算过的人：空页（而不是报错）
	if err := s.ListOrders(ctx, dto.SettlementOrderGetPageReq{SupplierUserId: 103}, &page); err != nil {
		t.Fatalf("unsettled supplier list: %v", err)
	}
	if page.Count != 0 || page.List == nil {
		t.Fatalf("unsettled supplier page = %+v, want empty non-nil", page)
	}
}

// 家族视角与用量下钻：后台结算面按家族出（供应商 + 名下子供应商的账单
// 一起列，行上带归属；lastOrder 同口径），工作台面只看自己的；结算单清
// 单的 includeSubs 同口径；账单用量下钻按 (站点, 渠道, 模型) 聚合、按站
// 点换算单位折美元，别人的账单按不存在回。
func TestSettlementFamilyScopeAndUsages(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	// 103（子供应商）设为 101 的名下：家族 = 101 + 103
	if err := db.Model(&adminmodels.SysUser{}).Where("user_id = ?", 103).
		Update("create_by", 101).Error; err != nil {
		t.Fatalf("adopt sub: %v", err)
	}
	s := settlementsSvc(db)
	ctx := context.Background()
	if _, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil {
		t.Fatalf("run daily: %v", err)
	}

	// 家族面：两家的账单一起出（101 的 3.5 + 103 的 2.0），归属随行
	var family dto.SettlementPage
	if err := s.ListForSupplier(ctx, 101, dto.SettlementGetPageReq{}, &family, true); err != nil {
		t.Fatalf("family list: %v", err)
	}
	if family.Count != 2 || len(family.List) != 2 {
		t.Fatalf("family page = %d rows (count %d), want 2", len(family.List), family.Count)
	}
	owners := map[string]string{}
	for i := range family.List {
		owners[family.List[i].Username] = family.List[i].BillDate
	}
	if owners["supplier1"] == "" || owners["sub1"] == "" {
		t.Fatalf("family owners = %v, want supplier1 + sub1", owners)
	}
	// 自己面：只有自己的账本
	var own dto.SettlementPage
	if err := s.ListForSupplier(ctx, 101, dto.SettlementGetPageReq{}, &own, false); err != nil {
		t.Fatalf("own list: %v", err)
	}
	if own.Count != 1 {
		t.Fatalf("own count = %d, want 1", own.Count)
	}

	// 按归属各自落单（子供应商的账单以 103 名义结算），家族清单看到两张
	var bills []models.SettlementBill
	db.Where("supplier_user_id IN ?", []int{101, 103}).Order("supplier_user_id ASC").Find(&bills)
	if len(bills) != 2 {
		t.Fatalf("bills = %d, want 2", len(bills))
	}
	var order101, order103 dto.SettlementOrderView
	if err := s.Settle(ctx, 101, []int{bills[0].Id}, 7.2, 20.16, "母账结算", 104, &order101); err != nil {
		t.Fatalf("settle 101: %v", err)
	}
	if err := s.Settle(ctx, 103, []int{bills[1].Id}, 7.2, 7.2, "", 104, &order103); err != nil {
		t.Fatalf("settle 103: %v", err)
	}
	var orders dto.SettlementOrderPage
	if err := s.ListOrders(ctx, dto.SettlementOrderGetPageReq{SupplierUserId: 101, IncludeSubs: true}, &orders); err != nil {
		t.Fatalf("family orders: %v", err)
	}
	if orders.Count != 2 || len(orders.List) != 2 {
		t.Fatalf("family orders = %d rows (count %d), want 2", len(orders.List), orders.Count)
	}
	// 不带 includeSubs：只有自己的单
	if err := s.ListOrders(ctx, dto.SettlementOrderGetPageReq{SupplierUserId: 101}, &orders); err != nil {
		t.Fatalf("own orders: %v", err)
	}
	if orders.Count != 1 || orders.List[0].SupplierUserId != 101 {
		t.Fatalf("own orders = %+v, want only 101", orders.List)
	}

	// 用量下钻：101 的账单按 (站点, 渠道, 模型) 聚合——site1 渠道 1 三模型
	// 各 1.0（unit 500000），site2 渠道 1 的 gpt-4o 0.5（缺单位兜默认）
	var bill101 models.SettlementBill
	db.Where("supplier_user_id = ?", 101).First(&bill101)
	var usages []dto.SettlementBillUsageView
	if err := s.BillUsages(ctx, bill101.Id, &usages); err != nil {
		t.Fatalf("usages: %v", err)
	}
	if len(usages) != 4 {
		t.Fatalf("usages = %+v (%d), want 4 groups", usages, len(usages))
	}
	byKey := map[string]dto.SettlementBillUsageView{}
	for _, u := range usages {
		byKey[u.SiteName+"/"+u.ChannelName+"/"+u.ModelName] = u
	}
	if u := byKey["site1//gpt-4o"]; u.Requests != 1 || u.UsageUsd != 1.0 {
		t.Fatalf("site1 gpt-4o = %+v, want 1 request / 1.0", u)
	}
	if u := byKey["site2//gpt-4o"]; u.UsageUsd != 0.5 {
		t.Fatalf("site2 gpt-4o = %+v, want 0.5", u)
	}
	// 工作台面：自己的可读，别人的按不存在回
	if err := s.PortalBillUsages(ctx, 101, bill101.Id, &usages); err != nil {
		t.Fatalf("portal usages own: %v", err)
	}
	if err := s.PortalBillUsages(ctx, 103, bill101.Id, &usages); err == nil ||
		!strings.Contains(err.Error(), "账单不存在") {
		t.Fatalf("portal usages others: err = %v", err)
	}
}
