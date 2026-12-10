package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

// 标记结算迁移：锚点表、写端点、按钮与授权一次落齐，重放无害。锚点已于
// 1854000000000 退役（运行时模型删除），这里 AutoMigrate 用迁移文件内的
// legacy 快照结构——1851000000000 当时建的表长什么样，只有它知道。
func TestNasubSettlementMarkMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(
		&adminmodels.SysApi{}, &adminmodels.SysMenu{}, &adminmodels.SysRole{},
		&common.Migration{},
		&legacySettlementMark{},
	); err != nil {
		t.Fatalf("migrate base: %v", err)
	}
	if err := db.Create(&adminmodels.SysRole{RoleKey: "admin", RoleName: "管理员"}).Error; err != nil {
		t.Fatalf("seed admin role: %v", err)
	}
	// 页面 9651 与目录 9547 由 1847000000000 / 1809000000000 播种；这里直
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

	const version = "1851000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1851000000000NasubSettlementMark(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// ---- sys_api：标记结算端点 ----
	var api adminmodels.SysApi
	if err := db.Where("id = ?", nasubSettlementMarkApi).First(&api).Error; err != nil {
		t.Fatalf("mark api: %v", err)
	}
	if api.Path != "/api/v1/nasub/settlements/mark" || api.Action != "POST" ||
		api.Handle != "go-admin/app/nasub/apis.Settlements.MarkSettled" {
		t.Fatalf("mark api = %+v", api)
	}

	// ---- 锚点表：唯一索引在位（一供应商一行） ----
	if err := db.Create(&legacySettlementMark{SupplierUserId: 101, SettledThrough: "2026-12-08",
		SettledUsage: 1, SettledAmount: 1, MarkedBy: 1, MarkedAt: 1}).Error; err != nil {
		t.Fatalf("seed mark: %v", err)
	}
	dup := legacySettlementMark{SupplierUserId: 101, SettledThrough: "2026-12-09"}
	if err := db.Create(&dup).Error; err == nil {
		t.Fatalf("duplicate mark row accepted, want unique index rejection")
	}

	// ---- 按钮：挂结算记录页，键控正确 ----
	var btn adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubSettlementMarkMenu).First(&btn).Error; err != nil {
		t.Fatalf("mark button: %v", err)
	}
	if btn.MenuType != "F" || btn.ParentId != nasubSettlementsMenu ||
		btn.Permission != "nasub:settlements:mark" {
		t.Fatalf("mark button = %+v", btn)
	}

	// ---- 授权：admin 拿到按钮 ----
	var admin adminmodels.SysRole
	if err := db.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
		t.Fatalf("admin role: %v", err)
	}
	var grants int64
	if err := db.Table("sys_role_menu").
		Where("role_id = ? AND menu_id = ?", admin.RoleId, nasubSettlementMarkMenu).
		Count(&grants).Error; err != nil || grants != 1 {
		t.Fatalf("grants = %d (%v), want 1", grants, err)
	}

	// ---- 重放幂等：计数不涨 ----
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubSettlementMarkMenu).
		Count(&grants).Error; err != nil || grants != 1 {
		t.Fatalf("button rows after replay = %d (%v), want 1", grants, err)
	}
}
