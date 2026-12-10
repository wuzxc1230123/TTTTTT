package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

// 「请求日志管理」→「请求日志」改名：先走真链（1842000000000 播面），再跑
// 本迁移，title 换字、其余列不动，重放幂等，菜单行缺失时响亮失败。
func TestNasubAdminLogsMenuTitleMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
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
	// 播面走真迁移，不手工造行——改名的对象得是链的产物
	if err := _1842000000000NasubAdminLogsMenu(db, "1842000000000"); err != nil {
		t.Fatalf("seed page via 1842: %v", err)
	}

	const version = "1865000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1865000000000NasubAdminLogsMenuTitle(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	var page adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubAdminLogsMenu).First(&page).Error; err != nil {
		t.Fatalf("page menu: %v", err)
	}
	if page.Title != "请求日志" || page.MenuName != "NaSubAdminLogs" ||
		page.Path != "/nasub/admin/logs" || page.ParentId != 9547 || page.Component != "/nasub/admin/logs/index" {
		t.Fatalf("page menu = %+v", page)
	}

	// 重放：单行 UPDATE 幂等，不复制行。
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var menuCount int64
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubAdminLogsMenu).Count(&menuCount).Error; err != nil || menuCount != 1 {
		t.Fatalf("replay menus = %d (%v), want 1", menuCount, err)
	}
	if err := db.Where("menu_id = ?", nasubAdminLogsMenu).First(&page).Error; err != nil {
		t.Fatalf("replay page menu: %v", err)
	}
	if page.Title != "请求日志" {
		t.Fatalf("replay title = %q, want 请求日志", page.Title)
	}
}

// 菜单行缺失（迁移链断裂）：响亮失败，不静默吞掉改名。
func TestNasubAdminLogsMenuTitleMigrationWithoutMenu(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&adminmodels.SysMenu{}, &adminmodels.SysRole{}, &adminmodels.SysApi{}, &common.Migration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	if err := _1865000000000NasubAdminLogsMenuTitle(db, "1865000000000"); err == nil {
		t.Fatal("migrate without page menu: want an error, got nil")
	}
}
