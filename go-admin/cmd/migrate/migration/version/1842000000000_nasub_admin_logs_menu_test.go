package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

// 请求日志管理播种：菜单 9595、sys_api 9654、admin 授权，重放幂等，目录
// 缺行时响亮失败。
func TestNasubAdminLogsMenuMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	// sys_role_menu 是 SysRole 的 many2many 连接表，AutoMigrate 一并建出
	if err := db.AutoMigrate(&adminmodels.SysMenu{}, &adminmodels.SysRole{}, &adminmodels.SysApi{}, &common.Migration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 9547 目录由 1809000000000 播种；缺行说明迁移链断裂
	if err := db.Create(&adminmodels.SysMenu{MenuId: 9547, MenuName: "NaSubAdminOpsDir", Title: "配置与运维", MenuType: "M"}).Error; err != nil {
		t.Fatalf("seed ops dir: %v", err)
	}
	admin := adminmodels.SysRole{RoleKey: "admin", RoleName: "系统管理员"}
	if err := db.Create(&admin).Error; err != nil {
		t.Fatalf("seed admin role: %v", err)
	}

	const version = "1842000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1842000000000NasubAdminLogsMenu(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	var page adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubAdminLogsMenu).First(&page).Error; err != nil {
		t.Fatalf("page menu: %v", err)
	}
	if page.MenuName != "NaSubAdminLogs" || page.Title != "请求日志管理" ||
		page.ParentId != 9547 || page.Component != "/nasub/admin/logs/index" {
		t.Fatalf("page menu = %+v", page)
	}

	var apiRow adminmodels.SysApi
	if err := db.Where("id = ?", nasubAdminLogsApiBase).First(&apiRow).Error; err != nil {
		t.Fatalf("sys_api row: %v", err)
	}
	if apiRow.Path != "/api/v1/nasub/admin/logs" || apiRow.Action != "GET" {
		t.Fatalf("sys_api = %+v", apiRow)
	}

	grants := func() int64 {
		t.Helper()
		var n int64
		if err := db.Table("sys_role_menu").
			Where("role_id = ? AND menu_id = ?", admin.RoleId, nasubAdminLogsMenu).
			Count(&n).Error; err != nil {
			t.Fatalf("count grants: %v", err)
		}
		return n
	}
	if n := grants(); n != 1 {
		t.Fatalf("grants = %d, want 1", n)
	}

	// 重放：upsert 更新原行、授权 NOT EXISTS，计数不变。
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var menuCount int64
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubAdminLogsMenu).Count(&menuCount).Error; err != nil || menuCount != 1 {
		t.Fatalf("replay menus = %d (%v), want 1", menuCount, err)
	}
	if n := grants(); n != 1 {
		t.Fatalf("replay grants = %d, want 1", n)
	}
}

// 目录行缺失（迁移链断裂）：响亮失败，不播孤儿菜单。
func TestNasubAdminLogsMenuMigrationWithoutDir(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&adminmodels.SysMenu{}, &adminmodels.SysRole{}, &adminmodels.SysApi{}, &common.Migration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&adminmodels.SysRole{RoleKey: "admin", RoleName: "系统管理员"}).Error; err != nil {
		t.Fatalf("seed role: %v", err)
	}

	if err := _1842000000000NasubAdminLogsMenu(db, "1842000000000"); err == nil {
		t.Fatal("migrate without ops dir: want an error, got nil")
	}
}
