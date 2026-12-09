package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

// 供应商与子供应商的控制台菜单授权：9500/9501 两行 sys_role_menu，重放
// 幂等，角色未播种时零行通过，菜单行缺失时响亮失败。
func TestNasubPortalConsoleMenuMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	// sys_role_menu 是 SysRole 的 many2many 连接表，AutoMigrate 一并建出
	if err := db.AutoMigrate(&adminmodels.SysMenu{}, &adminmodels.SysRole{}, &common.Migration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 1812000000000 的产物：两行控制台菜单已经在库里
	menus := []adminmodels.SysMenu{
		{MenuId: 9500, MenuName: "OverviewDir", Title: "总览与账户", MenuType: "M"},
		{MenuId: 9501, MenuName: "Dashboard", Title: "控制台", MenuType: "C"},
	}
	if err := db.Create(&menus).Error; err != nil {
		t.Fatalf("seed console menus: %v", err)
	}
	seedRole := func(key, name string) adminmodels.SysRole {
		t.Helper()
		role := adminmodels.SysRole{RoleKey: key, RoleName: name}
		if err := db.Create(&role).Error; err != nil {
			t.Fatalf("seed role %s: %v", key, err)
		}
		return role
	}
	portal := seedRole("nasub_portal", "供应商")
	portalSub := seedRole("nasub_portal_sub", "子供应商")
	admin := seedRole("admin", "系统管理员")

	grants := func(roleId int) int64 {
		t.Helper()
		var n int64
		if err := db.Table("sys_role_menu").
			Where("role_id = ? AND menu_id IN ?", roleId, nasubPortalConsoleMenus).
			Count(&n).Error; err != nil {
			t.Fatalf("count grants: %v", err)
		}
		return n
	}

	const version = "1840000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1840000000000NasubPortalConsoleMenu(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	if n := grants(portal.RoleId); n != 2 {
		t.Fatalf("portal grants = %d, want 2", n)
	}
	if n := grants(portalSub.RoleId); n != 2 {
		t.Fatalf("portal_sub grants = %d, want 2", n)
	}
	if n := grants(admin.RoleId); n != 0 {
		t.Fatalf("admin grants = %d, want 0 (admin 由 1812000000000 自行授权)", n)
	}

	// 重放：NOT EXISTS 播授权，计数不变。
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	if n := grants(portal.RoleId); n != 2 {
		t.Fatalf("replay portal grants = %d, want 2", n)
	}
	if n := grants(portalSub.RoleId); n != 2 {
		t.Fatalf("replay portal_sub grants = %d, want 2", n)
	}
}

// 角色未播种（迁移链未跑全）：零行通过，版本照记——角色管理页可后补。
func TestNasubPortalConsoleMenuMigrationWithoutRoles(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&adminmodels.SysMenu{}, &adminmodels.SysRole{}, &common.Migration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	menus := []adminmodels.SysMenu{
		{MenuId: 9500, MenuName: "OverviewDir", Title: "总览与账户", MenuType: "M"},
		{MenuId: 9501, MenuName: "Dashboard", Title: "控制台", MenuType: "C"},
	}
	if err := db.Create(&menus).Error; err != nil {
		t.Fatalf("seed console menus: %v", err)
	}

	if err := _1840000000000NasubPortalConsoleMenu(db, "1840000000000"); err != nil {
		t.Fatalf("migrate without roles: %v", err)
	}
	var n int64
	if err := db.Table("sys_role_menu").Count(&n).Error; err != nil || n != 0 {
		t.Fatalf("grants = %d (%v), want 0", n, err)
	}
}

// 菜单行缺失（迁移链断裂或行被手工删过）：响亮失败，不播孤儿授权。
func TestNasubPortalConsoleMenuMigrationWithoutMenus(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&adminmodels.SysMenu{}, &adminmodels.SysRole{}, &common.Migration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&adminmodels.SysRole{RoleKey: "nasub_portal", RoleName: "供应商"}).Error; err != nil {
		t.Fatalf("seed role: %v", err)
	}

	if err := _1840000000000NasubPortalConsoleMenu(db, "1840000000000"); err == nil {
		t.Fatal("migrate without console menus: want an error, got nil")
	}
}
