package service

import (
	"context"
	"testing"

	"github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

// adminLogsDB 给请求日志测试装库：密钥测试库之外加 sys_user（提交人
// 用户名随行）。
func adminLogsDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := keysDB(t)
	if err := db.AutoMigrate(&adminmodels.SysUser{}, &models.PortalProfile{}); err != nil {
		t.Fatalf("migrate admin logs: %v", err)
	}
	return db
}

// seedLogRow 落一条有归属的消费日志（时间递增，id 递增）。
func seedLogRow(t *testing.T, db *gorm.DB, siteId int, at int64, logId int64, keyId int, owner int, model string, quota int64) {
	t.Helper()
	row := models.KeyRequestLog{
		SiteId: int64(siteId), LogId: logId, CreatedAt: at,
		SupplyKeyId: keyId, ChannelRowId: keyId * 10, NewapiChannelId: int(logId),
		OwnerUserId: owner, ModelName: model, PromptTokens: 100, CompletionTokens: 200,
		Quota: quota, UseTime: 1,
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed log row: %v", err)
	}
}

// TestAdminLogs 全局明细的面：时间倒序、归属与批次随行、额度按站点单位
// 折算、游标续页严格推进、label/model 过滤、范围与 limit 校验。
func TestAdminLogs(t *testing.T) {
	db := adminLogsDB(t)

	// 两站点（单位不同）+ 一批次 + 提交人
	if err := db.Create(&models.Site{Id: 1, Name: "s1", BaseUrl: "http://s1", QuotaPerUnit: 500000}).Error; err != nil {
		t.Fatalf("seed site 1: %v", err)
	}
	if err := db.Create(&models.Site{Id: 2, Name: "s2", BaseUrl: "http://s2", QuotaPerUnit: 1000000}).Error; err != nil {
		t.Fatalf("seed site 2: %v", err)
	}
	if err := db.Create(&models.SupplyKey{Id: 11, SubmitId: "sub-1", Label: "批次A", OwnerUserId: 7}).Error; err != nil {
		t.Fatalf("seed supply key: %v", err)
	}
	if err := db.Create(&adminmodels.SysUser{UserId: 7, Username: "gys", NickName: "n"}).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}

	// 时间递增的三行（第 1 行最新）
	seedLogRow(t, db, 1, 1000, 31, 11, 7, "gpt-4o", 500000)
	seedLogRow(t, db, 2, 2000, 32, 11, 7, "claude", 1000000)
	seedLogRow(t, db, 1, 3000, 33, 11, 7, "gpt-4o", 250000)

	svc := &Keys{Service: service.Service{Orm: db, Log: logger.NewHelper(logger.DefaultLogger)}}
	ctx := context.Background()

	// ---- 范围与 limit 校验 ----
	if err := svc.AdminLogs(ctx, dto.AdminLogGetReq{Start: 0, End: 100}, &dto.AdminLogPage{}); err == nil {
		t.Fatal("start=0: want a validation error")
	}
	if err := svc.AdminLogs(ctx, dto.AdminLogGetReq{Start: 2000, End: 1000}, &dto.AdminLogPage{}); err == nil {
		t.Fatal("end<=start: want a validation error")
	}
	if err := svc.AdminLogs(ctx, dto.AdminLogGetReq{Start: 1, End: 1 + models.KeyLogRetentionSec + 1}, &dto.AdminLogPage{}); err == nil {
		t.Fatal("span>retention: want a validation error")
	}

	// ---- 第一页：limit=2，时间倒序，next 指向第 2 行 ----
	var page dto.AdminLogPage
	if err := svc.AdminLogs(ctx, dto.AdminLogGetReq{Start: 1, End: 9999, Limit: 2}, &page); err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if len(page.List) != 2 {
		t.Fatalf("page 1 rows = %d, want 2", len(page.List))
	}
	if page.List[0].CreatedAt != 3000 || page.List[1].CreatedAt != 2000 {
		t.Fatalf("page 1 order = [%d, %d], want [3000, 2000]", page.List[0].CreatedAt, page.List[1].CreatedAt)
	}
	if page.Next == nil || page.Next.CreatedAt != 2000 || page.Next.LogId != 32 || page.Next.SiteId != 2 {
		t.Fatalf("page 1 next = %+v", page.Next)
	}

	// 归属与折算：第 1 行 site 1（单位 500000）→ $0.5；第 2 行 site 2
	// （单位 1000000）→ $1.0
	if page.List[0].QuotaUsd != 0.5 || page.List[1].QuotaUsd != 1.0 {
		t.Fatalf("quotaUsd = [%v, %v], want [0.5, 1.0]", page.List[0].QuotaUsd, page.List[1].QuotaUsd)
	}
	if page.List[0].OwnerName != "gys" || page.List[0].SupplyLabel != "批次A" || page.List[0].SiteName != "s1" {
		t.Fatalf("row 0 = %+v", page.List[0])
	}

	// ---- 续页：游标带回，拿到余下一行，next 收口 ----
	if err := svc.AdminLogs(ctx, dto.AdminLogGetReq{Start: 1, End: 9999, Limit: 2,
		CursorAt: page.Next.CreatedAt, CursorLogId: page.Next.LogId, CursorSiteId: page.Next.SiteId}, &page); err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if len(page.List) != 1 || page.List[0].CreatedAt != 1000 || page.Next != nil {
		t.Fatalf("page 2 = %d rows, next %+v", len(page.List), page.Next)
	}

	// ---- 过滤：label 模糊、model 精确 ----
	if err := svc.AdminLogs(ctx, dto.AdminLogGetReq{Start: 1, End: 9999, Label: "批次"}, &page); err != nil {
		t.Fatalf("label filter: %v", err)
	}
	if len(page.List) != 3 {
		t.Fatalf("label filter rows = %d, want 3", len(page.List))
	}
	if err := svc.AdminLogs(ctx, dto.AdminLogGetReq{Start: 1, End: 9999, ModelName: "gpt-4o"}, &page); err != nil {
		t.Fatalf("model filter: %v", err)
	}
	if len(page.List) != 2 {
		t.Fatalf("model filter rows = %d, want 2", len(page.List))
	}
}

// TestPortalLogsScope 工作台「请求日志」的家族口径：供应商 = 自己 + 名下
// 子供应商（create_by 链），子供应商 = 仅自己；家族外与无档案账号的行
// 不可见。
func TestPortalLogsScope(t *testing.T) {
	db := adminLogsDB(t)
	if err := db.AutoMigrate(&models.PortalProfile{}); err != nil {
		t.Fatalf("migrate portal profile: %v", err)
	}

	// 家族：7 = 供应商（Level 1），8 = 7 创建的子供应商，9 = 别人家
	for _, u := range []adminmodels.SysUser{
		{UserId: 7, Username: "supplier", NickName: "n"},
		{UserId: 8, Username: "sub", NickName: "n", CreateBy: 7},
		{UserId: 9, Username: "other", NickName: "n"},
	} {
		if err := db.Create(&u).Error; err != nil {
			t.Fatalf("seed user %d: %v", u.UserId, err)
		}
	}
	for id, level := range map[int]int{7: models.LevelSupplier, 8: models.LevelSub, 9: models.LevelSupplier} {
		if err := db.Create(&models.PortalProfile{UserId: id, Level: level}).Error; err != nil {
			t.Fatalf("seed profile %d: %v", id, err)
		}
	}

	if err := db.Create(&models.Site{Id: 1, Name: "s1", BaseUrl: "http://s1", QuotaPerUnit: 500000}).Error; err != nil {
		t.Fatalf("seed site: %v", err)
	}

	// 三家的日志各一行（8 的子供应商行时间最新）
	seedLogRow(t, db, 1, 1000, 41, 21, 7, "m-a", 100000)
	seedLogRow(t, db, 1, 2000, 42, 22, 8, "m-b", 100000)
	seedLogRow(t, db, 1, 3000, 43, 23, 9, "m-c", 100000)

	svc := &Keys{Service: service.Service{Orm: db, Log: logger.NewHelper(logger.DefaultLogger)}}
	ctx := context.Background()

	// 供应商（7）：自己 + 子供应商（8）两行，别家（9）不可见
	var page dto.AdminLogPage
	if err := svc.PortalLogs(ctx, 7, dto.AdminLogGetReq{Start: 1, End: 9999}, &page); err != nil {
		t.Fatalf("supplier logs: %v", err)
	}
	if len(page.List) != 2 || page.List[0].OwnerName != "sub" || page.List[1].OwnerName != "supplier" {
		t.Fatalf("supplier scope = %+v", page.List)
	}

	if !page.List[0].OwnerIsSubSupplier || page.List[1].OwnerIsSubSupplier {
		t.Fatal("incorrect sub supplier markers")
	}
	for _, tc := range []struct {
		name  string
		count int
	}{{"su", 2}, {"sub", 1}, {"other", 0}, {"%", 0}} {
		if err := svc.PortalLogs(ctx, 7, dto.AdminLogGetReq{Start: 1, End: 9999, Supplier: tc.name}, &page); err != nil {
			t.Fatal(err)
		}
		if len(page.List) != tc.count {
			t.Fatalf("supplier %q: got %d", tc.name, len(page.List))
		}
	}
	if err := db.Create(&models.SupplyKeyChannel{SupplyKeyId: 22, SiteId: 1, Models: "[\"pushed-a\",\"pushed-b\"]"}).Error; err != nil {
		t.Fatal(err)
	}
	var channel models.SupplyKeyChannel
	if err := db.Where("supply_key_id = ?", 22).First(&channel).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&models.KeyRequestLog{}).Where("log_id = ?", 42).Update("channel_row_id", channel.Id).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.PortalLogs(ctx, 7, dto.AdminLogGetReq{Start: 1, End: 9999, Owner: 8}, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.List) != 1 || len(page.List[0].PushModels) != 2 || page.List[0].PushModels[0] != "pushed-a" {
		t.Fatalf("sub supplier push models: %+v", page.List)
	}
	if err := svc.PortalLogs(ctx, 7, dto.AdminLogGetReq{Start: 1, End: 9999, Owner: 9}, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.List) != 0 {
		t.Fatal("foreign supplier logs leaked")
	}
	if err := svc.AdminLogs(ctx, dto.AdminLogGetReq{Start: 1, End: 9999}, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.List) != 3 {
		t.Fatalf("admin scope: %+v", page.List)
	}
	if err := svc.AdminLogs(ctx, dto.AdminLogGetReq{Start: 1, End: 9999, Supplier: "su"}, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.List) != 2 || !page.List[0].OwnerIsSubSupplier || page.List[1].OwnerIsSubSupplier || len(page.List[0].PushModels) != 2 {
		t.Fatalf("admin supplier metadata: %+v", page.List)
	}
	for _, tc := range []struct {
		req   dto.AdminLogGetReq
		count int
	}{
		{dto.AdminLogGetReq{Start: 1, End: 9999, FamilyOwner: 7}, 2},
		{dto.AdminLogGetReq{Start: 1, End: 9999, FamilyOwner: 7, Supplier: "other"}, 0},
		{dto.AdminLogGetReq{Start: 1, End: 9999, Owner: 8}, 1},
		{dto.AdminLogGetReq{Start: 1, End: 9999, FamilyOwner: 8}, 1},
	} {
		if err := svc.AdminLogs(ctx, tc.req, &page); err != nil {
			t.Fatal(err)
		}
		if len(page.List) != tc.count {
			t.Fatalf("admin scoped logs: %+v, rows %+v", tc.req, page.List)
		}
	}
	// 子供应商（8）：仅自己一行
	if err := svc.PortalLogs(ctx, 8, dto.AdminLogGetReq{Start: 1, End: 9999}, &page); err != nil {
		t.Fatalf("sub logs: %v", err)
	}
	if len(page.List) != 1 || page.List[0].OwnerName != "sub" {
		t.Fatalf("sub scope = %+v", page.List)
	}

	// 无名下子供应商的供应商（9）：仅自己一行
	if err := svc.PortalLogs(ctx, 9, dto.AdminLogGetReq{Start: 1, End: 9999}, &page); err != nil {
		t.Fatalf("lone supplier logs: %v", err)
	}
	if len(page.List) != 1 || page.List[0].OwnerName != "other" {
		t.Fatalf("lone supplier scope = %+v", page.List)
	}

	// 提交人收窄：家族内挑一个（8 的行）——与可见域 AND
	if err := svc.PortalLogs(ctx, 7, dto.AdminLogGetReq{Start: 1, End: 9999, Owner: 8}, &page); err != nil {
		t.Fatalf("supplier owner filter: %v", err)
	}
	if len(page.List) != 1 || page.List[0].OwnerName != "sub" {
		t.Fatalf("owner filter scope = %+v", page.List)
	}

	// 过滤叠加在家族口径上：label 命中别家批次时也不越界（行集仍是家族内）
	if err := db.Create(&models.SupplyKey{Id: 21, SubmitId: "s-a", Label: "批次A", OwnerUserId: 7}).Error; err != nil {
		t.Fatalf("seed key: %v", err)
	}
	if err := db.Create(&models.SupplyKey{Id: 23, SubmitId: "s-c", Label: "批次C", OwnerUserId: 9}).Error; err != nil {
		t.Fatalf("seed key: %v", err)
	}
	if err := svc.PortalLogs(ctx, 7, dto.AdminLogGetReq{Start: 1, End: 9999, Label: "批次"}, &page); err != nil {
		t.Fatalf("supplier label filter: %v", err)
	}
	if len(page.List) != 1 || page.List[0].SupplyLabel != "批次A" {
		t.Fatalf("label scope = %+v", page.List)
	}
	if err := db.Create(&models.ChannelType{Value: "log_category", Name: "Log Category"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&models.SupplyKey{}).Where("id IN ?", []int{21, 23}).Update("channel_type", "log_category").Error; err != nil {
		t.Fatal(err)
	}
	for _, category := range []string{"log", "Category"} {
		if err := svc.PortalLogs(ctx, 7, dto.AdminLogGetReq{Start: 1, End: 9999, ChannelType: category}, &page); err != nil {
			t.Fatal(err)
		}
		if len(page.List) != 1 || page.List[0].ChannelTypeName != "Log Category" {
			t.Fatalf("category filter: %+v", page.List)
		}
	}
}

// TestPortalKeysListOwnerFilter 工作台「密钥管理」的家族口径与提交人过滤：
// 供应商全家族两行、按子供应商收窄一行；子供应商仅自己一行；行随行
// 提交人 id 与用户名。
func TestPortalKeysListOwnerFilter(t *testing.T) {
	db := adminLogsDB(t)
	if err := db.AutoMigrate(&models.PortalProfile{}); err != nil {
		t.Fatalf("migrate portal profile: %v", err)
	}

	// 家族：7 = 供应商（Level 1），8 = 7 创建的子供应商，9 = 别人家
	for _, u := range []adminmodels.SysUser{
		{UserId: 7, Username: "supplier", NickName: "n"},
		{UserId: 8, Username: "sub", NickName: "n", CreateBy: 7},
		{UserId: 9, Username: "other", NickName: "n"},
	} {
		if err := db.Create(&u).Error; err != nil {
			t.Fatalf("seed user %d: %v", u.UserId, err)
		}
	}
	for id, level := range map[int]int{7: models.LevelSupplier, 8: models.LevelSub, 9: models.LevelSupplier} {
		if err := db.Create(&models.PortalProfile{UserId: id, Level: level}).Error; err != nil {
			t.Fatalf("seed profile %d: %v", id, err)
		}
	}
	for i, sub := range []struct {
		submit string
		owner  int
	}{
		{"sub-1", 7}, {"sub-2", 8}, {"sub-3", 9},
	} {
		if err := db.Create(&models.SupplyKey{Id: 30 + i, SubmitId: sub.submit, LineNo: i,
			Label: "批次" + sub.submit, ChannelType: "anthropic", OwnerUserId: sub.owner}).Error; err != nil {
			t.Fatalf("seed key %s: %v", sub.submit, err)
		}
	}

	svc := &Keys{Service: service.Service{Orm: db, Log: logger.NewHelper(logger.DefaultLogger)}}
	ctx := context.Background()

	// 供应商：家族两行（自己 + 子供应商），行带提交人 id/用户名
	list := make([]dto.SupplyKeyItem, 0)
	var count int64
	if err := svc.List(ctx, 7, dto.SupplyKeyGetPageReq{}, &list, &count); err != nil {
		t.Fatalf("supplier list: %v", err)
	}
	if count != 2 || len(list) != 2 {
		t.Fatalf("supplier list = %d rows, want 2", len(list))
	}
	byOwner := map[int]dto.SupplyKeyItem{}
	for _, r := range list {
		byOwner[r.OwnerUserId] = r
	}
	if byOwner[7].OwnerName != "supplier" || byOwner[8].OwnerName != "sub" {
		t.Fatalf("owner names = %v / %v", byOwner[7].OwnerName, byOwner[8].OwnerName)
	}

	// 供应商按子供应商收窄：只剩 sub-2
	list = make([]dto.SupplyKeyItem, 0)
	if err := svc.List(ctx, 7, dto.SupplyKeyGetPageReq{Owner: 8}, &list, &count); err != nil {
		t.Fatalf("owner filter: %v", err)
	}
	if count != 1 || len(list) != 1 || list[0].SubmitId != "sub-2" || list[0].OwnerUserId != 8 {
		t.Fatalf("owner filter = %+v", list)
	}

	// 子供应商：仅自己一行
	list = make([]dto.SupplyKeyItem, 0)
	if err := svc.List(ctx, 8, dto.SupplyKeyGetPageReq{}, &list, &count); err != nil {
		t.Fatalf("sub list: %v", err)
	}
	if count != 1 || list[0].SubmitId != "sub-2" {
		t.Fatalf("sub list = %+v", list)
	}
}

// TestFamily 家族成员清单：供应商 = 自己 + 名下子供应商（自己排首位）；
// 子供应商 = 仅自己——两页提交人筛选项的供给面。
func TestFamily(t *testing.T) {
	db := adminLogsDB(t)
	if err := db.AutoMigrate(&models.PortalProfile{}); err != nil {
		t.Fatalf("migrate portal profile: %v", err)
	}
	for _, u := range []adminmodels.SysUser{
		{UserId: 7, Username: "supplier", NickName: "n"},
		{UserId: 8, Username: "sub1", NickName: "n", CreateBy: 7},
		{UserId: 9, Username: "sub2", NickName: "n", CreateBy: 7},
	} {
		if err := db.Create(&u).Error; err != nil {
			t.Fatalf("seed user %d: %v", u.UserId, err)
		}
	}
	for id, level := range map[int]int{7: models.LevelSupplier, 8: models.LevelSub, 9: models.LevelSub} {
		if err := db.Create(&models.PortalProfile{UserId: id, Level: level}).Error; err != nil {
			t.Fatalf("seed profile %d: %v", id, err)
		}
	}

	svc := &Keys{Service: service.Service{Orm: db, Log: logger.NewHelper(logger.DefaultLogger)}}
	ctx := context.Background()

	// 供应商：自己排首位，子供应商按 user id 序随后
	family, err := svc.Family(ctx, 7)
	if err != nil {
		t.Fatalf("family: %v", err)
	}
	if len(family) != 3 {
		t.Fatalf("family = %d members, want 3", len(family))
	}
	if family[0].UserId != 7 || family[0].Username != "supplier" || family[0].Level != models.LevelSupplier {
		t.Fatalf("family[0] = %+v, want self first", family[0])
	}
	if family[1].UserId != 8 || family[2].UserId != 9 {
		t.Fatalf("family children = %+v", family[1:])
	}

	// 子供应商：仅自己
	family, err = svc.Family(ctx, 8)
	if err != nil {
		t.Fatalf("sub family: %v", err)
	}
	if len(family) != 1 || family[0].UserId != 8 {
		t.Fatalf("sub family = %+v", family)
	}
}
