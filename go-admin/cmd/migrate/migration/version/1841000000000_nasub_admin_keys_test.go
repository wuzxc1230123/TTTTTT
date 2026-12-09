package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

// 后台密钥管理播种（1841 号位重落）：菜单 9588 + 按钮位 9589-9592、
// sys_api 9646-9652、admin 授权，重放幂等。
func TestNasubAdminKeysMigration(t *testing.T) {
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

	const version = "1841000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1841000000000NasubAdminKeys(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	var page adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubAdminKeysMenu).First(&page).Error; err != nil {
		t.Fatalf("page menu: %v", err)
	}
	if page.MenuName != "NaSubAdminKeys" || page.Title != "密钥管理" ||
		page.ParentId != 9547 || page.Component != "/nasub/admin/keys/index" {
		t.Fatalf("page menu = %+v", page)
	}

	var apiCount int64
	if err := db.Model(&adminmodels.SysApi{}).
		Where("id BETWEEN ? AND ?", nasubAdminKeysApiBase, nasubAdminKeysApiBase+6).
		Count(&apiCount).Error; err != nil || apiCount != 7 {
		t.Fatalf("sys_api rows = %d (%v), want 7", apiCount, err)
	}

	grants := func() int64 {
		t.Helper()
		var n int64
		if err := db.Table("sys_role_menu").
			Where("role_id = ? AND menu_id BETWEEN ? AND ?", admin.RoleId, nasubAdminKeysMenu, nasubAdminKeysBtnBase+3).
			Count(&n).Error; err != nil {
			t.Fatalf("count grants: %v", err)
		}
		return n
	}
	if n := grants(); n != 5 {
		t.Fatalf("grants = %d, want 5", n)
	}

	// 重放：upsert 更新原行、授权 NOT EXISTS，计数不变。
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var menuCount int64
	if err := db.Model(&adminmodels.SysMenu{}).
		Where("menu_id BETWEEN ? AND ?", nasubAdminKeysMenu, nasubAdminKeysBtnBase+3).
		Count(&menuCount).Error; err != nil || menuCount != 5 {
		t.Fatalf("replay menus = %d (%v), want 5", menuCount, err)
	}
	if n := grants(); n != 5 {
		t.Fatalf("replay grants = %d, want 5", n)
	}
}
