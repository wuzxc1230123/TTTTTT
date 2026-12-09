package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

// 系统管理菜单归位：孤儿挂载的用户/角色管理回到系统管理 2，参数设置隐藏。
// 重放无害（UPDATE 自带 WHERE 守卫，二次执行零变化）。
func TestAdminMenusRegroup(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&adminmodels.SysMenu{}, &common.Migration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 孤儿现状：用户/角色管理挂在已删除的 9500 下；参数设置可见。
	rows := []adminmodels.SysMenu{
		{MenuId: 2, MenuName: "Admin", Title: "系统管理", MenuType: "M", ParentId: 0, Paths: "/0/2", Visible: "0"},
		{MenuId: 3, MenuName: "SysUserManage", Title: "用户管理", MenuType: "C", ParentId: 9500, Paths: "/0/9500/3", Sort: 3, Visible: "0"},
		{MenuId: 52, MenuName: "SysRoleManage", Title: "角色管理", MenuType: "C", ParentId: 9500, Paths: "/0/9500/52", Sort: 4, Visible: "0"},
		{MenuId: 540, MenuName: "SysConfigSet", Title: "参数设置", MenuType: "C", ParentId: 2, Paths: "/0/2/540", Sort: 20, Visible: "0"},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	const version = "1811000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1811000000000AdminMenusRegroup(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	var user, role, cfg adminmodels.SysMenu
	if err := db.Where("menu_id = ?", 3).First(&user).Error; err != nil {
		t.Fatalf("user menu: %v", err)
	}
	if err := db.Where("menu_id = ?", 52).First(&role).Error; err != nil {
		t.Fatalf("role menu: %v", err)
	}
	if err := db.Where("menu_id = ?", 540).First(&cfg).Error; err != nil {
		t.Fatalf("config menu: %v", err)
	}
	if user.ParentId != 2 || user.Paths != "/0/2/3" || user.Sort != 3 || user.Title != "用户管理" {
		t.Fatalf("user menu = %+v, want parent 2 paths /0/2/3 sort 3 title kept", user)
	}
	if role.ParentId != 2 || role.Paths != "/0/2/52" || role.Sort != 4 || role.Title != "角色管理" {
		t.Fatalf("role menu = %+v, want parent 2 paths /0/2/52 sort 4 title kept", role)
	}
	if cfg.Visible != "1" {
		t.Fatalf("config menu visible = %q, want hidden", cfg.Visible)
	}

	// 重放：先拿掉版本记录（真实 runner 按版本去重不会重跑，这里模拟重放），
	// UPDATE 自带 WHERE 守卫，二次执行应零变化。
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var replay adminmodels.SysMenu
	if err := db.Where("menu_id = ?", 3).First(&replay).Error; err != nil {
		t.Fatalf("replay user menu: %v", err)
	}
	if replay.ParentId != user.ParentId || replay.Paths != user.Paths || replay.Sort != user.Sort || replay.Title != user.Title || replay.MenuName != user.MenuName {
		t.Fatalf("replay changed user menu: %+v vs %+v", replay, user)
	}
}
