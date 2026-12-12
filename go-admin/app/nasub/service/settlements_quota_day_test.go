package service

// settlements_quota_day_test.go —— 方式2结算（每日额度差值）的专项用例：
// 收盘差值出账（最大折扣模型）、新渠道 0 开盘、昨日收盘缺失保守停走、
// 混装渠道按成员行数比例拆分、出账闸门按结算方式分流、模块勾选校验。
import (
	"context"
	"strings"
	"testing"
	"time"

	adminmodels "go-admin/app/admin/models"
	commonmodels "go-admin/common/models"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

// seedQuotaWorld 方式2的最小世界：供应商 101/102（各自一本账）、站点 90
// （quota_daily、全模块、换算单位 500000）、openai 规则（quota-a 折 1、
// quota-b 折 2）、两把钥各归一位供应商。返回账单日的日始/日终。
func seedQuotaWorld(t *testing.T, db *gorm.DB, date string) (int64, int64) {
	t.Helper()
	dayStart, dayEnd := billDay(t, date)
	if err := db.Create(&adminmodels.SysRole{RoleId: 5, RoleName: "供应商", RoleKey: models.RoleKeyPortal}).Error; err != nil {
		t.Fatalf("seed supplier role: %v", err)
	}
	users := []adminmodels.SysUser{
		{UserId: 101, Username: "supplier1", NickName: "甲供应商", RoleId: 5, Status: "2"},
		{UserId: 102, Username: "supplier2", NickName: "乙供应商", RoleId: 5, Status: "2"},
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
	site := models.Site{
		Model: commonmodels.Model{Id: 90}, Name: "quota-site", BaseUrl: "https://q.example.com",
		Platform: "newapi_token", Enabled: true, QuotaPerUnit: 500000,
		Modules: `["logRead","stateRead","board","catalog"]`, SettleMode: models.SettleModeQuotaDaily,
	}
	if err := db.Create(&site).Error; err != nil {
		t.Fatalf("seed site: %v", err)
	}
	rule := models.SitePushRule{
		Model: commonmodels.Model{Id: 90}, SiteId: 90, ChannelType: "openai", GroupName: "default", Split: 1, Enabled: true,
		Models: `[{"model":"quota-a","rate":1,"enabled":true},{"model":"quota-b","rate":2,"enabled":true}]`,
	}
	if err := db.Create(&rule).Error; err != nil {
		t.Fatalf("seed rule: %v", err)
	}
	keys := []models.SupplyKey{
		{Model: commonmodels.Model{Id: 201}, OwnerUserId: 101, ChannelType: "openai", Label: "q-101", SubmitId: "q1"},
		{Model: commonmodels.Model{Id: 202}, OwnerUserId: 102, ChannelType: "openai", Label: "q-102", SubmitId: "q2"},
	}
	for i := range keys {
		if err := db.Create(&keys[i]).Error; err != nil {
			t.Fatalf("seed key %d: %v", keys[i].Id, err)
		}
	}
	return dayStart, dayEnd
}

// quotaChannel 播一条渠道成员行（channelID 为站点渠道 id，行主键自增——
// 同渠道多行共用 channelID；bornAt 显式指定建成时刻，gorm 对非零 CreatedAt
// 不覆盖）。
func quotaChannel(t *testing.T, db *gorm.DB, _, ownerSupplyKey, channelID int, bornAt time.Time) {
	t.Helper()
	row := models.SupplyKeyChannel{
		SiteId:          90,
		SupplyKeyId:     ownerSupplyKey,
		ChannelType:     "openai",
		State:           models.SupplyKeyChannelCreated,
		NewapiChannelId: &channelID,
		ChannelName:     "q-ch",
		Split:           1,
	}
	row.CreatedAt = bornAt
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed channel %d: %v", channelID, err)
	}
}

// quotaClose 播一行收盘读数。
func quotaClose(t *testing.T, db *gorm.DB, channelID int, day string, closeQuota int64) {
	t.Helper()
	row := models.SiteQuotaDay{SiteId: 90, NewapiChannelId: channelID, Day: day, CloseQuota: closeQuota, ReadAt: time.Now().Unix()}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed close %d %s: %v", channelID, day, err)
	}
}

func mustQuotaData(t *testing.T, db *gorm.DB, billDate string, start int64) map[int]*settleBillData {
	t.Helper()
	data, _, err := settlementsSvc(db).computeQuotaDeltaDay(context.Background(), billDate, start, nil)
	if err != nil {
		t.Fatalf("compute quota delta day: %v", err)
	}
	return data
}

// 主链路：渠道差值出账，折扣取规则模型并集解析后的最大值，明细一行 =
// 最大折扣的模型。差值 250 quota → 0.0005 美元 × 2（quota-b）= 0.001。
func TestQuotaDeltaDayBillsMaxDiscountModel(t *testing.T) {
	db := settlementsDB(t)
	dayStart, _ := seedQuotaWorld(t, db, "2026-12-08")
	quotaChannel(t, db, 201, 201, 7, time.Unix(dayStart-86400, 0))
	quotaClose(t, db, 7, "2026-12-07", 100)
	quotaClose(t, db, 7, "2026-12-08", 350)

	data := mustQuotaData(t, db, "2026-12-08", dayStart)
	bill, ok := data[101]
	if !ok {
		t.Fatalf("no bill for supplier 101: %+v", data)
	}
	if len(bill.items) != 1 {
		t.Fatalf("items=%+v, want single max-discount line", bill.items)
	}
	item := bill.items[0]
	if item.ModelName != "quota-b" || item.Rate != 2 {
		t.Fatalf("item=%+v, want quota-b at rate 2（折扣最大值模型）", item)
	}
	if item.UsageUsd != 0.0005 || item.AmountUsd != 0.001 {
		t.Fatalf("item usage/amount = %v/%v, want 0.0005/0.001", item.UsageUsd, item.AmountUsd)
	}
	if bill.rows != 1 {
		t.Fatalf("rows=%d, want 1 channel", bill.rows)
	}
}

// 新渠道 0 开盘：昨日无收盘、首行建成晚于昨日日界 → delta = 今日收盘 − 0；
// 诞生更早但缺昨日收盘的渠道保守停走（差值 0，不虚账）。
func TestQuotaDeltaDayZeroOpenAndHold(t *testing.T) {
	db := settlementsDB(t)
	dayStart, _ := seedQuotaWorld(t, db, "2026-12-08")
	// ch8 今天建成（born ≥ 日始 → 晚于昨日日界）→ 0 开盘
	quotaChannel(t, db, 201, 201, 8, time.Unix(dayStart+10, 0))
	quotaClose(t, db, 8, "2026-12-08", 50)
	// ch9 十天前建成、缺昨日收盘 → 停走，不出账
	quotaChannel(t, db, 201, 201, 9, time.Unix(dayStart-86400*10, 0))
	quotaClose(t, db, 9, "2026-12-08", 999)

	data := mustQuotaData(t, db, "2026-12-08", dayStart)
	bill, ok := data[101]
	if !ok {
		t.Fatalf("no bill for supplier 101: %+v", data)
	}
	if bill.items[0].UsageUsd != 0.0001 { // 50 / 500000
		t.Fatalf("usage=%v, want 0.0001（只有 0 开盘的 ch8 出账）", bill.items[0].UsageUsd)
	}
}

// 混装渠道：两个供应商的密钥同块（成员行 2:1），差值按行数比例拆，
// 各出一本账明细行（同模型同折扣）。
func TestQuotaDeltaDayMixedOwnerProportionalSplit(t *testing.T) {
	db := settlementsDB(t)
	dayStart, _ := seedQuotaWorld(t, db, "2026-12-08")
	quotaChannel(t, db, 201, 201, 10, time.Unix(dayStart-86400, 0))
	quotaChannel(t, db, 201, 201, 10, time.Unix(dayStart-86400, 0)) // 同渠道第二行（owner101 两行）
	quotaChannel(t, db, 202, 202, 10, time.Unix(dayStart-86400, 0)) // owner102 一行
	quotaClose(t, db, 10, "2026-12-07", 0)
	quotaClose(t, db, 10, "2026-12-08", 300000) // 0.6 美元：101 拿 0.4、102 拿 0.2

	data := mustQuotaData(t, db, "2026-12-08", dayStart)
	b1, ok := data[101]
	if !ok || len(b1.items) != 1 || b1.items[0].UsageUsd != 0.4 || b1.items[0].AmountUsd != 0.8 {
		t.Fatalf("supplier 101 bill=%+v, want 0.4×2=0.8", b1)
	}
	b2, ok := data[102]
	if !ok || len(b2.items) != 1 || b2.items[0].UsageUsd != 0.2 || b2.items[0].AmountUsd != 0.4 {
		t.Fatalf("supplier 102 bill=%+v, want 0.2×2=0.4", b2)
	}
}

// 出账闸门按结算方式分流：方式2缺该日收盘行 → quotaLag 让路；方式1照走
// 日志游标；未勾「日志读取」模块的方式1站点不堵账（模块关闸=不出账不拦路）。
func TestLaggingSitesSplitsBySettleModeAndModules(t *testing.T) {
	db := settlementsDB(t)
	seedQuotaWorld(t, db, "2026-12-08")
	_, end := billDay(t, "2026-12-08")

	// 方式2站点：有渠道、无收盘 → quotaLag
	channelID := 7
	if err := db.Create(&models.SupplyKeyChannel{SiteId: 90, SupplyKeyId: 201,
		NewapiChannelId: &channelID, State: models.SupplyKeyChannelCreated}).Error; err != nil {
		t.Fatal(err)
	}
	// 方式1站点（模块全勾）：游标没收全 → logLag
	if err := db.Exec("UPDATE nasub_site SET settle_mode = 'log', modules = ? WHERE id = 90", `["logRead","stateRead"]`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.KeyLogCursor{SiteId: 90, CursorAt: end - 1}).Error; err != nil {
		t.Fatal(err)
	}
	logLag, quotaLag, ok := settlementsSvc(db).laggingSites(context.Background(), "2026-12-08", end)
	if !ok || len(logLag) != 1 || logLag[0] != 90 || len(quotaLag) != 0 {
		t.Fatalf("log site behind cursor should lag: log=%v quota=%v ok=%v", logLag, quotaLag, ok)
	}

	// 方式2恢复：补收盘行 → quota 闸门放行；同站点换回方式2 + 未勾日志
	// 模块 → 日志游标再落后也不堵。
	if err := db.Exec("UPDATE nasub_site SET settle_mode = 'quota_daily', modules = ? WHERE id = 90", `["stateRead","board","catalog"]`).Error; err != nil {
		t.Fatal(err)
	}
	quotaClose(t, db, 7, "2026-12-08", 100)
	logLag, quotaLag, ok = settlementsSvc(db).laggingSites(context.Background(), "2026-12-08", end)
	if !ok || len(logLag) != 0 || len(quotaLag) != 0 {
		t.Fatalf("quota site with close and logRead off should not lag: log=%v quota=%v ok=%v", logLag, quotaLag, ok)
	}
}

// 模块勾选校验：结算方式对模块的硬约束在保存时复核（方式2必含渠道读取、
// 方式1必含日志读取），缺省（空方式 + 空勾选）= 日志结算 + 全模块。
func TestSiteBuildRowModulesAndSettleMode(t *testing.T) {
	svc := &Sites{}
	base := dto.SiteControl{Name: "s", BaseUrl: "https://m.example.com", Platform: models.PlatformNewAPIToken, Token: "t"}

	if _, _, err := svc.buildRow(dto.SiteControl(base), 1, "tester"); err != nil {
		t.Fatalf("default form should pass: %v", err)
	}
	quota := base
	quota.SettleMode = models.SettleModeQuotaDaily
	quota.Modules = []string{models.SiteModuleLogRead, models.SiteModuleBoard}
	if _, _, err := svc.buildRow(quota, 1, "tester"); err == nil || !strings.Contains(err.Error(), "渠道读取") {
		t.Fatalf("quota_daily without stateRead should be rejected: %v", err)
	}
	quota.Modules = append(quota.Modules, models.SiteModuleStateRead)
	if _, _, err := svc.buildRow(quota, 1, "tester"); err == nil || !strings.Contains(err.Error(), "分组") {
		t.Fatalf("quota_daily without catalog should be rejected: %v", err)
	}
	quota.Modules = append(quota.Modules, models.SiteModuleCatalog)
	row, _, err := svc.buildRow(quota, 1, "tester")
	if err != nil {
		t.Fatalf("quota_daily with stateRead+catalog should pass: %v", err)
	}
	if row.SettleMode != models.SettleModeQuotaDaily {
		t.Fatalf("settle mode = %q", row.SettleMode)
	}
	logMode := base
	logMode.SettleMode = models.SettleModeLog
	logMode.Modules = []string{models.SiteModuleStateRead}
	if _, _, err := svc.buildRow(logMode, 1, "tester"); err == nil || !strings.Contains(err.Error(), "日志读取") {
		t.Fatalf("log without logRead should be rejected: %v", err)
	}
	bad := base
	bad.Modules = []string{"noSuchModule"}
	if _, _, err := svc.buildRow(bad, 1, "tester"); err == nil {
		t.Fatal("unknown module key should be rejected")
	}
}
