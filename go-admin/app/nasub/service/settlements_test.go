package service

import (
	"context"
	"errors"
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
		&models.SupplyKeyChannel{}, &models.KeyLogCursor{},
		&models.SettlementBill{}, &models.SettlementBillItem{},
		&models.SettlementMark{}, &models.SettlementReconcile{},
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
//   - sub1（103，子代理角色、无档案）同样有用量——子代理自己也出账；admin
//     （104，两个工作台角色都不挂）是平台号，不出账。
//
// 期望（2026-12-08 当天）：
//
//	supplier1: usage = 3.5, amount = 2.8（claude-3 1.0×0.8 + gpt-4o 1.5×0.5
//	                                          + gpt-4o-mini 1.0×1）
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
	log(1, 1, 101, "gpt-4o-mini", 500000, 200) // 1.0 × 面值（停用行）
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
	if bill1.UsageUsd != 3.5 || bill1.AmountUsd != 2.8 || bill1.LogRows != 4 || bill1.GeneratedName != "测试" {
		t.Fatalf("bill1 = %+v, want usage 3.5 / amount 2.8 / rows 4", bill1)
	}
	var items []models.SettlementBillItem
	db.Where("bill_id = ?", bill1.Id).Order("model_name ASC").Find(&items)
	if len(items) != 3 {
		t.Fatalf("items = %d, want 3", len(items))
	}
	// 逐项：gpt-4o 1.5/0.5→1.0、gpt-4o-mini 1.0/1.0、claude-3 1.0/0.8
	byName := map[string]models.SettlementBillItem{}
	for _, it := range items {
		byName[it.ModelName] = it
	}
	if it := byName["gpt-4o"]; it.UsageUsd != 1.5 || it.AmountUsd != 1.0 || it.Rate != 0.666667 {
		t.Fatalf("gpt-4o item = %+v, want usage 1.5 amount 1.0 rate 0.666667", it)
	}
	if it := byName["gpt-4o-mini"]; it.UsageUsd != 1.0 || it.AmountUsd != 1.0 || it.Rate != 1 {
		t.Fatalf("gpt-4o-mini item = %+v, want face value", it)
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
	if after.UsageUsd != 4.5 || after.AmountUsd != 3.3 || after.LogRows != 5 {
		t.Fatalf("bill after late log = %+v, want usage 4.5 amount 3.3 rows 5", after)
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
	if page.UsageTotal != 6.5 || page.AmountTotal != 4.0 {
		t.Fatalf("totals = %v/%v, want 6.5/4.0", page.UsageTotal, page.AmountTotal)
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
	if err := s.ListForSupplier(ctx, 101, dto.SettlementGetPageReq{}, &page); err != nil {
		t.Fatalf("list for supplier: %v", err)
	}
	if page.Count != 1 || page.List[0].UsageUsd != 3.5 || page.AmountTotal != 2.8 {
		t.Fatalf("supplier page = %+v", page)
	}
	if err := s.ListForSupplier(ctx, 424242, dto.SettlementGetPageReq{}, &page); err == nil || !strings.Contains(err.Error(), "供应商不存在") {
		t.Fatalf("unknown supplier: err = %v", err)
	}

	// 明细：金额降序、同金额按模型名升序（gpt-4o 与 gpt-4o-mini 都 1.0，
	// 名字序 gpt-4o 在前）
	var bill models.SettlementBill
	db.Where("supplier_user_id = ?", 101).First(&bill)
	var items []dto.SettlementItemView
	if err := s.Items(ctx, bill.Id, &items); err != nil {
		t.Fatalf("items: %v", err)
	}
	if len(items) != 3 || items[0].ModelName != "gpt-4o" || items[2].ModelName != "claude-3" {
		t.Fatalf("items = %+v, want amount desc (claude-3 last)", items)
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

// 三口径与结算锚点：本次（本行）/ 距上次结算（锚点之后的未结合计）/ 累
// 计总（到本行日为止）实时聚合；MarkSettled 落锚后「距上次结算」从锚点
// 之后起算、锚点行快照该次结算的用量与金额；无锚点时「距上次结算」退
// 化为累计总。
func TestSettlementThreeTotalsAndMark(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	// 12-07 给 supplier1 再补一天用量（1.0 × 0.5）：两天的账可谈「距上次
	// 结算」与「累计」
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
	// 时钟拨到 12-10 正午（UTC）：昨天 = 12-09，12-07/12-08 都可标记
	day10, _ := billDay(t, "2026-12-10")
	s.nowf = func() int64 { return day10 + 12*3600 }
	if _, err := s.RunDaily(ctx, "2026-12-07", "定时", false); err != nil {
		t.Fatalf("run 12-07: %v", err)
	}
	if _, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil {
		t.Fatalf("run 12-08: %v", err)
	}

	// ---- 无锚点：距上次结算 = 累计总（从未结算） ----
	var page dto.SettlementPage
	if err := s.ListForSupplier(ctx, 101, dto.SettlementGetPageReq{}, &page); err != nil {
		t.Fatalf("list: %v", err)
	}
	if page.Count != 2 || len(page.List) != 2 {
		t.Fatalf("page = %d rows (count %d), want 2", len(page.List), page.Count)
	}
	if page.Mark != nil {
		t.Fatalf("mark = %+v, want nil（从未结算）", page.Mark)
	}
	// 行序 bill_date DESC：首行 12-08（3.5/2.8），次行 12-07（1.0/0.5）
	r8, r7 := page.List[0], page.List[1]
	if r8.BillDate != "2026-12-08" || r7.BillDate != "2026-12-07" {
		t.Fatalf("order = %s, %s, want 12-08 first", r8.BillDate, r7.BillDate)
	}
	if r8.CumulativeUsage != 4.5 || r8.CumulativeAmount != 3.3 || r8.SinceSettleUsage != 4.5 || r8.SinceSettleAmount != 3.3 {
		t.Fatalf("12-08 row = %+v, want cumulative/since 4.5/3.3", r8)
	}
	if r7.CumulativeUsage != 1.0 || r7.CumulativeAmount != 0.5 || r7.SinceSettleUsage != 1.0 || r7.SinceSettleAmount != 0.5 {
		t.Fatalf("12-07 row = %+v, want cumulative/since 1.0/0.5", r7)
	}

	// ---- 落锚到 12-07：快照该次结算（1.0/0.5），距上次结算从 12-08 起算 ----
	var mark dto.SettlementMarkView
	if err := s.MarkSettled(ctx, 101, "2026-12-07", 104, &mark); err != nil {
		t.Fatalf("mark 12-07: %v", err)
	}
	if mark.SettledThrough != "2026-12-07" || mark.SettledUsage != 1.0 || mark.SettledAmount != 0.5 {
		t.Fatalf("mark view = %+v, want through 12-07 with 1.0/0.5", mark)
	}
	if err := s.ListForSupplier(ctx, 101, dto.SettlementGetPageReq{}, &page); err != nil {
		t.Fatalf("list after mark: %v", err)
	}
	if page.Mark == nil || page.Mark.SettledThrough != "2026-12-07" || page.Mark.SettledAmount != 0.5 {
		t.Fatalf("page mark = %+v", page.Mark)
	}
	r8, r7 = page.List[0], page.List[1]
	if r8.SinceSettleUsage != 3.5 || r8.SinceSettleAmount != 2.8 || r8.CumulativeUsage != 4.5 || r8.CumulativeAmount != 3.3 {
		t.Fatalf("12-08 row after mark = %+v, want since 3.5/2.8 cumulative 4.5/3.3", r8)
	}
	// 12-07 的行：已结清（≤ 锚点），距上次结算归零；累计仍含它
	if r7.SinceSettleUsage != 0 || r7.SinceSettleAmount != 0 || r7.CumulativeUsage != 1.0 {
		t.Fatalf("12-07 row after mark = %+v, want since 0 cumulative 1.0", r7)
	}

	// ---- 再标到 12-08：区间 (12-07, 12-08] = 3.5/2.8，全部结清 ----
	if err := s.MarkSettled(ctx, 101, "2026-12-08", 104, &mark); err != nil {
		t.Fatalf("mark 12-08: %v", err)
	}
	if mark.SettledThrough != "2026-12-08" || mark.SettledUsage != 3.5 || mark.SettledAmount != 2.8 {
		t.Fatalf("mark view = %+v, want through 12-08 with 3.5/2.8", mark)
	}
	if err := s.ListForSupplier(ctx, 101, dto.SettlementGetPageReq{}, &page); err != nil {
		t.Fatalf("list after mark 12-08: %v", err)
	}
	if page.List[0].SinceSettleAmount != 0 || page.List[1].SinceSettleAmount != 0 {
		t.Fatalf("after settle-all, since should be 0: %+v", page.List)
	}

	// ---- 全库面每行带锚点日 ----
	if err := s.List(ctx, dto.SettlementGetPageReq{}, &page); err != nil {
		t.Fatalf("admin list: %v", err)
	}
	for i := range page.List {
		if page.List[i].SupplierUserId == 101 && page.List[i].SettledThrough != "2026-12-08" {
			t.Fatalf("admin row settledThrough = %q, want 2026-12-08", page.List[i].SettledThrough)
		}
	}
	// 操作者用户名由清单 join 解析（104 = admin）
	if page.Mark != nil {
		t.Fatalf("admin page mark should be nil, got %+v", page.Mark)
	}

	// ---- 工作台面（PortalList 同源）：供应商自己看得到锚点 ----
	if err := s.PortalList(ctx, 101, dto.SettlementGetPageReq{}, &page); err != nil {
		t.Fatalf("portal list: %v", err)
	}
	if page.Mark == nil || page.Mark.SettledThrough != "2026-12-08" || page.Mark.MarkedByName != "admin" {
		t.Fatalf("portal mark = %+v, want through 12-08 by admin", page.Mark)
	}
}

// MarkSettled 的校验口径：供应商存在性、日期格式、只能标到已出账的日子
// （≤ 昨日 UTC）、锚点只能前进、区间内必须有账单。
func TestSettlementMarkValidations(t *testing.T) {
	db := settlementsDB(t)
	seedSettlementWorld(t, db, "2026-12-08")
	s := settlementsSvc(db)
	ctx := context.Background()
	day10, _ := billDay(t, "2026-12-10")
	s.nowf = func() int64 { return day10 + 12*3600 }
	if _, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil {
		t.Fatalf("run: %v", err)
	}
	var out dto.SettlementMarkView

	if err := s.MarkSettled(ctx, 424242, "2026-12-08", 104, &out); err == nil || !strings.Contains(err.Error(), "供应商不存在") {
		t.Fatalf("unknown supplier: err = %v", err)
	}
	if err := s.MarkSettled(ctx, 101, "2026/12/08", 104, &out); err == nil || !strings.Contains(err.Error(), "日期不合法") {
		t.Fatalf("bad date: err = %v", err)
	}
	// 今天（12-10）与明天都不行：只能标到已出账的日子（≤ 昨日 12-09）
	for _, d := range []string{"2026-12-10", "2026-12-11"} {
		if err := s.MarkSettled(ctx, 101, d, 104, &out); err == nil || !strings.Contains(err.Error(), "已出账") {
			t.Fatalf("future date %s: err = %v", d, err)
		}
	}
	// 标到没有账单的日子：区间内无账可结
	if err := s.MarkSettled(ctx, 101, "2026-12-01", 104, &out); err == nil || !strings.Contains(err.Error(), "没有账单") {
		t.Fatalf("empty interval: err = %v", err)
	}
	// 首标成功后：倒退与原地重打都拒绝
	if err := s.MarkSettled(ctx, 101, "2026-12-08", 104, &out); err != nil {
		t.Fatalf("first mark: %v", err)
	}
	for _, d := range []string{"2026-12-07", "2026-12-08"} {
		if err := s.MarkSettled(ctx, 101, d, 104, &out); err == nil || !strings.Contains(err.Error(), "只能前进") {
			t.Fatalf("backward mark %s: err = %v", d, err)
		}
	}
	// 一供应商一行：标记两次（前进）后表里仍是一行
	var marks int64
	db.Model(&models.SettlementMark{}).Where("supplier_user_id = ?", 101).Count(&marks)
	if marks != 1 {
		t.Fatalf("mark rows = %d, want 1", marks)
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
	if bill.AmountUsd != 2.8 {
		t.Fatalf("amount = %v, want 2.8", bill.AmountUsd)
	}
	// 快照落在账上：supplier1 的四个键（含面值命中的 gpt-4o-mini 与 site2
	// 的无规则面值——后来才配的规则不追溯这两类）
	rates := parseRates(bill.RateSnapshot)
	if rates == nil || len(rates) != 4 ||
		rates["1:openai:gpt-4o"] != 0.5 || rates["1:openai:gpt-4o-mini"] != 1 ||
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
	// 金额 = 2.8 + 1.0×0.5（快照价）+ 1.0×0.3（新模型当前价）= 3.6
	if bill.AmountUsd != 3.6 || bill.UsageUsd != 5.5 {
		t.Fatalf("bill after late = %+v, want usage 5.5 amount 3.6", bill)
	}
	rates = parseRates(bill.RateSnapshot)
	if rates == nil || len(rates) != 5 || rates["1:openai:gpt-4o"] != 0.5 || rates["1:openai:new-model"] != 0.3 {
		t.Fatalf("snapshot after late = %v (len %d), want 5 keys（旧键 0.5 不动、新键 0.3 并入）", rates, len(rates))
	}

	// 显式 reprice：按当前规则重算单价。site1 的 gpt-4o 2.0×0.1 + mini
	// 1.0×1（停用行面值）+ claude-3 0.8 + new-model 0.3 + site2 的 gpt-4o
	// 0.5×1（无规则面值）= 2.8；同日 103 的 gpt-4o 也改按 0.1（1.0 → 0.2）
	if n, err := s.RunDaily(ctx, "2026-12-08", "重算", true); err != nil || n != 2 {
		t.Fatalf("reprice: n=%d err=%v, want 2（101 与 103 的单价都变了）", n, err)
	}
	if err := db.Where("supplier_user_id = ?", 101).First(&bill).Error; err != nil {
		t.Fatalf("bill after reprice: %v", err)
	}
	if bill.AmountUsd != 2.8 {
		t.Fatalf("reprice bill = %+v, want amount 2.8", bill)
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
	// 清单行带对账状态
	var page dto.SettlementPage
	if err := s.List(ctx, dto.SettlementGetPageReq{}, &page); err != nil {
		t.Fatalf("list: %v", err)
	}
	for i := range page.List {
		if page.List[i].BillDate == "2026-12-08" && page.List[i].ReconcileState != models.SettleReconcileOK {
			t.Fatalf("row reconcileState = %q, want ok", page.List[i].ReconcileState)
		}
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
	if bill.AmountUsd != 2.8 {
		t.Fatalf("bill after diff = %+v, want amount 2.8（对账不改账）", bill)
	}
	if err := s.List(ctx, dto.SettlementGetPageReq{}, &page); err != nil {
		t.Fatalf("list after diff: %v", err)
	}
	for i := range page.List {
		if page.List[i].BillDate == "2026-12-08" && page.List[i].ReconcileState != models.SettleReconcileDiff {
			t.Fatalf("row reconcileState = %q, want diff", page.List[i].ReconcileState)
		}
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

// 折扣快照损坏的兜底：坏 JSON 按无快照处理——重算按当前规则计价、不报
// 错（存量/损坏数据不该挡住出账，保存即重写快照自愈）。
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
	if _, err := s.RunDaily(ctx, "2026-12-08", "定时", false); err != nil {
		t.Fatalf("re-run with corrupt snapshot: %v", err)
	}
	var bill models.SettlementBill
	db.Where("supplier_user_id = ?", 101).First(&bill)
	// site1 gpt-4o 1.0×0.1 + mini 1.0×1（停用行面值）+ claude-3 0.8 + site2
	// gpt-4o 0.5×1 = 2.4（按当前规则）；快照若被误用则是 2.8 不动
	if bill.AmountUsd != 2.4 {
		t.Fatalf("amount = %v, want 2.4（坏快照按无快照走当前规则）", bill.AmountUsd)
	}
	// 自愈：重算后快照被当前规则重写（可解析）
	if rates := parseRates(bill.RateSnapshot); rates == nil || rates["1:openai:gpt-4o"] != 0.1 {
		t.Fatalf("snapshot after heal = %v, want gpt-4o 0.1", rates)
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
