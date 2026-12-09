package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

func openSettlementOpsEnv(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(
		&adminmodels.SysApi{}, &adminmodels.SysMenu{}, &adminmodels.SysRole{},
		&common.Migration{},
		&models.SettlementBill{}, &models.SettlementBillItem{},
	); err != nil {
		t.Fatalf("migrate base: %v", err)
	}
	if err := db.Create(&adminmodels.SysRole{RoleKey: "admin", RoleName: "管理员"}).Error; err != nil {
		t.Fatalf("seed admin role: %v", err)
	}
	// 目录 9547 与页面 9651 由 1809000000000 / 1847000000000 播种；这里直
	// 接补上，按钮才挂得上去
	dir := adminmodels.SysMenu{MenuId: nasubAdminOpsDir, MenuName: "NaSubAdminOpsDir",
		Title: "配置与运维", Path: "/nasub-ops", Paths: "/0/9547",
		MenuType: "M", ParentId: 0, Component: "Layout", Sort: 115, Visible: "0", IsFrame: "1"}
	if err := db.Create(&dir).Error; err != nil {
		t.Fatalf("seed ops dir: %v", err)
	}
	page := adminmodels.SysMenu{MenuId: nasubSettlementsMenu, MenuName: "NaSubAdminSettlements",
		Title: "结算记录", Path: "/nasub/admin/settlements", Paths: "/0/9547/9651",
		MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/settlements/index",
		Sort: 15, Visible: "0", IsFrame: "1"}
	if err := db.Create(&page).Error; err != nil {
		t.Fatalf("seed page: %v", err)
	}
	return db
}

// 折扣快照 + 重算迁移：RateSnapshot 列补齐（AutoMigrate）、写端点、按钮
// 与授权一次落齐，重放无害。
func TestNasubSettlementRecomputeMigration(t *testing.T) {
	db := openSettlementOpsEnv(t)
	const version = "1852000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1852000000000NasubSettlementRecompute(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// ---- RateSnapshot 列在位（旧库补列、新库直建）----
	if err := db.Create(&models.SettlementBill{
		SupplierUserId: 101, BillDate: "2026-12-08", UsageUsd: 1, AmountUsd: 1,
		RateSnapshot: `{"1:openai:gpt-4o":0.5}`,
	}).Error; err != nil {
		t.Fatalf("bill with snapshot: %v", err)
	}
	var bill models.SettlementBill
	if err := db.Where("supplier_user_id = ?", 101).First(&bill).Error; err != nil ||
		bill.RateSnapshot != `{"1:openai:gpt-4o":0.5}` {
		t.Fatalf("snapshot roundtrip = %q (%v)", bill.RateSnapshot, err)
	}

	// ---- sys_api：重算端点 ----
	var api adminmodels.SysApi
	if err := db.Where("id = ?", nasubSettlementRecomputeApi).First(&api).Error; err != nil {
		t.Fatalf("recompute api: %v", err)
	}
	if api.Path != "/api/v1/nasub/settlements/recompute" || api.Action != "POST" ||
		api.Handle != "go-admin/app/nasub/apis.Settlements.RecomputeDay" {
		t.Fatalf("recompute api = %+v", api)
	}

	// ---- 按钮：挂结算记录页，键控正确 ----
	var btn adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubSettlementRecomputeMenu).First(&btn).Error; err != nil {
		t.Fatalf("recompute button: %v", err)
	}
	if btn.MenuType != "F" || btn.ParentId != nasubSettlementsMenu ||
		btn.Permission != "nasub:settlements:recompute" {
		t.Fatalf("recompute button = %+v", btn)
	}

	// ---- 授权：admin 拿到按钮 ----
	var admin adminmodels.SysRole
	if err := db.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
		t.Fatalf("admin role: %v", err)
	}
	var grants int64
	if err := db.Table("sys_role_menu").
		Where("role_id = ? AND menu_id = ?", admin.RoleId, nasubSettlementRecomputeMenu).
		Count(&grants).Error; err != nil || grants != 1 {
		t.Fatalf("grants = %d (%v), want 1", grants, err)
	}

	// ---- 重放幂等：计数不涨 ----
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubSettlementRecomputeMenu).
		Count(&grants).Error; err != nil || grants != 1 {
		t.Fatalf("button rows after replay = %d (%v), want 1", grants, err)
	}
}

// 对账读数表迁移：建表 + (站点, 账单日) 唯一索引在位，重放无害。
func TestNasubSettlementReconcileMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&common.Migration{}); err != nil {
		t.Fatalf("migrate base: %v", err)
	}

	const version = "1853000000000"
	if err := _1853000000000NasubSettlementReconcile(db, version); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&models.SettlementReconcile{
		SiteId: 1, BillDate: "2026-12-08", Status: "ok",
		LocalQuota: 100, RemoteQuota: 100, CheckedAt: 1,
	}).Error; err != nil {
		t.Fatalf("seed row: %v", err)
	}
	dup := models.SettlementReconcile{SiteId: 1, BillDate: "2026-12-08", Status: "diff"}
	if err := db.Create(&dup).Error; err == nil {
		t.Fatalf("duplicate row accepted, want unique index rejection")
	}

	// 重放无害
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	if err := _1853000000000NasubSettlementReconcile(db, version); err != nil {
		t.Fatalf("replay: %v", err)
	}
}
