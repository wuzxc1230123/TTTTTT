package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

// 控制台菜单恢复：总览与账户目录 + Dashboard 页面 + admin 授权，重放幂等。
func TestDashboardMenuMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	// sys_role_menu 是 SysRole 的 many2many 连接表，AutoMigrate 一并建出
	if err := db.AutoMigrate(&adminmodels.SysMenu{}, &adminmodels.SysRole{}, &common.Migration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&adminmodels.SysRole{RoleKey: "admin", RoleName: "管理员"}).Error; err != nil {
		t.Fatalf("seed admin role: %v", err)
	}

	const version = "1812000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1812000000000DashboardMenu(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	var dir, page adminmodels.SysMenu
	if err := db.Where("menu_id = ?", 9500).First(&dir).Error; err != nil {
		t.Fatalf("dir menu: %v", err)
	}
	if err := db.Where("menu_id = ?", 9501).First(&page).Error; err != nil {
		t.Fatalf("page menu: %v", err)
	}
	if dir.MenuName != "OverviewDir" || dir.MenuType != "M" || dir.Sort != 1 {
		t.Fatalf("dir menu = %+v", dir)
	}
	if page.MenuName != "Dashboard" || page.Title != "控制台" || page.ParentId != 9500 ||
		page.Component != "/dashboard/index" || page.Paths != "/0/9500/9501" {
		t.Fatalf("page menu = %+v", page)
	}

	var admin adminmodels.SysRole
	if err := db.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
		t.Fatalf("admin role: %v", err)
	}
	grants := func() int64 {
		t.Helper()
		var n int64
		if err := db.Table("sys_role_menu").
			Where("role_id = ? AND menu_id IN ?", admin.RoleId, []int{9500, 9501}).
			Count(&n).Error; err != nil {
			t.Fatalf("count grants: %v", err)
		}
		return n
	}
	if n := grants(); n != 2 {
		t.Fatalf("grants = %d, want 2", n)
	}

	// 重放：upsert 更新原行、授权 NOT EXISTS，计数不变。
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var menuCount, grantCount int64
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id IN ?", []int{9500, 9501}).Count(&menuCount).Error; err != nil || menuCount != 2 {
		t.Fatalf("replay menus = %d (%v), want 2", menuCount, err)
	}
	if grantCount = grants(); grantCount != 2 {
		t.Fatalf("replay grants = %d, want 2", grantCount)
	}
}
