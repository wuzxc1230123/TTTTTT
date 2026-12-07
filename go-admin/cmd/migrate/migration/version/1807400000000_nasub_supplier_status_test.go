package version

import (
	"testing"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

// 迁移后：两条启停接口、供应商管理页的启停按钮位（权限串 + 挂 9516 页下）
// 各就各位；admin 拿按钮面，总代角色拿工作台启停路由的 casbin 策略；重复
// 执行幂等（不重复插行、不报错）。
func TestSupplierStatusMigrationSeedsEverything(t *testing.T) {
	db := openBroadcastTables(t)
	seedIconRegressionRoles(t, db)

	if err := _1807400000000NasubSupplierStatus(db, "1807400000000"); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	for _, id := range []int{nasubStatusApiBase, nasubStatusApiBase + 1} {
		var api adminmodels.SysApi
		if err := db.First(&api, "id = ?", id).Error; err != nil {
			t.Fatalf("read api %d: %v", id, err)
		}
		if api.Action != "POST" {
			t.Fatalf("api %d action = %q, want POST", id, api.Action)
		}
	}
	var admin adminmodels.SysApi
	if err := db.First(&admin, "id = ?", nasubStatusApiBase).Error; err != nil || admin.Path != nasubAdminStatusPath {
		t.Fatalf("admin status path = %v (err %v), want %q", admin.Path, err, nasubAdminStatusPath)
	}

	var button adminmodels.SysMenu
	if err := db.First(&button, "menu_id = ?", nasubUsersStatusMenu).Error; err != nil {
		t.Fatalf("read button: %v", err)
	}
	if button.MenuType != "F" || button.ParentId != nasubUsersMenu || button.Permission != "nasub:users:status" ||
		button.Paths != "/0/9500/9516/9521" {
		t.Fatalf("button = %+v", button)
	}

	var adminRole adminmodels.SysRole
	if err := db.Where("role_key = ?", "admin").First(&adminRole).Error; err != nil {
		t.Fatalf("read admin role: %v", err)
	}
	var menus int64
	if err := db.Raw("SELECT COUNT(*) FROM sys_role_menu WHERE role_id = ? AND menu_id = ?",
		adminRole.RoleId, nasubUsersStatusMenu).Scan(&menus).Error; err != nil {
		t.Fatalf("count role menu: %v", err)
	}
	if menus != 1 {
		t.Fatalf("admin role menu rows = %d, want 1", menus)
	}

	var masterCasbin int64
	db.Table("casbin_rule").Where("v0 = ? AND v1 = ? AND v2 = ?", roleNasubPortalMaster, nasubSubStatusPath, "POST").Count(&masterCasbin)
	if masterCasbin != 1 {
		t.Fatalf("master casbin rows = %d, want 1", masterCasbin)
	}

	// 幂等：抹掉版本记录重放（真实框架按版本表跳过已执行的迁移），行数不翻倍。
	if err := db.Where("version = ?", "1807400000000").Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	if err := _1807400000000NasubSupplierStatus(db, "1807400000000"); err != nil {
		t.Fatalf("re-run: %v", err)
	}
	db.Model(&adminmodels.SysApi{}).Where("id >= ?", nasubStatusApiBase).Count(&menus)
	if menus != 2 {
		t.Fatalf("api rows after re-run = %d, want 2", menus)
	}
	db.Table("casbin_rule").Where("v0 = ? AND v1 = ?", roleNasubPortalMaster, nasubSubStatusPath).Count(&masterCasbin)
	if masterCasbin != 1 {
		t.Fatalf("master casbin rows after re-run = %d, want 1", masterCasbin)
	}
}
