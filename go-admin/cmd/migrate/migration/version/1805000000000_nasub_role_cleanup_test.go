package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

func openRoleCleanupTables(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&adminmodels.SysUser{}, &adminmodels.SysRole{}, &adminmodels.SysMenu{},
		&casbinRuleRow{}, &common.Migration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// 种子形状照抄存量库：admin + 工作台三角色（旧名/旧排序）+ 两个待下线的
// 「上号管理员」模板；后台页 9541 只授了 nasub_super，工作台 9601 挂在
// 9600 子树下；一个测试用户穿 nasub_admin。
func seedRoleCleanup(t *testing.T, db *gorm.DB) {
	t.Helper()
	roles := []adminmodels.SysRole{
		{RoleName: "系统管理员", RoleKey: "admin", RoleSort: 1},
		{RoleName: "供应商", RoleKey: "nasub_portal", RoleSort: 3},
		{RoleName: "供应商总代", RoleKey: "nasub_portal_master", RoleSort: 4},
		{RoleName: "子供应商", RoleKey: "nasub_portal_sub", RoleSort: 5},
		{RoleName: "上号管理员·全部数据", RoleKey: "nasub_super", RoleSort: 1},
		{RoleName: "上号管理员·仅名下", RoleKey: "nasub_admin", RoleSort: 2},
	}
	if err := db.Create(&roles).Error; err != nil {
		t.Fatalf("seed roles: %v", err)
	}
	menus := []adminmodels.SysMenu{
		{MenuId: 9541, MenuName: "NaSubAdminRequestLogs", Title: "请求日志", MenuType: "C", ParentId: 9500, Paths: "/0/9500/9541"},
		{MenuId: 9600, MenuName: "NaSubPortal", Title: "供应商工作台", MenuType: "M", ParentId: 0, Paths: "/0/9600"},
		{MenuId: 9601, MenuName: "NaSubPortalChannels", Title: "我的渠道", MenuType: "C", ParentId: 9600, Paths: "/0/9600/9601"},
	}
	if err := db.Create(&menus).Error; err != nil {
		t.Fatalf("seed menus: %v", err)
	}
	// 后台页只授给了 nasub_super；工作台页授给了 nasub_portal
	grants := []struct{ roleKey, menuId string }{
		{"nasub_super", "9541"},
		{"nasub_portal", "9601"},
	}
	for _, g := range grants {
		if err := db.Exec(
			"INSERT INTO sys_role_menu (role_id, menu_id) SELECT role_id, ? FROM sys_role WHERE role_key = ?",
			g.menuId, g.roleKey).Error; err != nil {
			t.Fatalf("seed role_menu %v: %v", g, err)
		}
	}
	policies := []casbinRuleRow{
		{Ptype: "p", V0: "nasub_super", V1: "/api/v1/nasub/request-logs", V2: "GET"},
		{Ptype: "p", V0: "nasub_admin", V1: "/api/v1/nasub/channels", V2: "GET"},
		{Ptype: "p", V0: "nasub_portal", V1: "/api/v1/nasub/channels", V2: "GET"},
	}
	if err := db.Create(&policies).Error; err != nil {
		t.Fatalf("seed casbin: %v", err)
	}
	admin := adminmodels.SysUser{Username: "staff", RoleId: roles[5].RoleId} // nasub_admin
	if err := db.Create(&admin).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
}

func TestNasubRoleCleanupKeepsFourRoles(t *testing.T) {
	db := openRoleCleanupTables(t)
	seedRoleCleanup(t, db)
	const version = "1805000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1805000000000NasubRoleCleanup(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	assertCount := func(stage, what string, want int64) {
		t.Helper()
		var got int64
		if err := db.Raw(what).Scan(&got).Error; err != nil {
			t.Fatalf("%s: %s: %v", stage, what, err)
		}
		if got != want {
			t.Errorf("%s: %s = %d, want %d", stage, what, got, want)
		}
	}

	// 删除路径无副作用可再验（重放前先抹掉本版本的迁移记录，运行器本来
	// 也不会重复调用已应用的版本）。
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")

	// 两个模板角色及其全部痕迹清空
	assertCount("roles", "SELECT COUNT(*) FROM sys_role WHERE role_key IN ('nasub_super','nasub_admin')", 0)
	assertCount("role_menu", "SELECT COUNT(*) FROM sys_role_menu WHERE role_id NOT IN (SELECT role_id FROM sys_role)", 0)
	assertCount("casbin", "SELECT COUNT(*) FROM casbin_rule WHERE v0 IN ('nasub_super','nasub_admin')", 0)
	assertCount("user_binding", "SELECT COUNT(*) FROM sys_user WHERE username = 'staff' AND role_id = 0", 1)

	// admin 终版固化：拿到 9541，仍不进工作台 9600 子树
	assertCount("admin_menu_9541",
		"SELECT COUNT(*) FROM sys_role_menu rm JOIN sys_role r ON r.role_id = rm.role_id "+
			"WHERE r.role_key = 'admin' AND rm.menu_id = 9541", 1)
	assertCount("admin_menu_portal_subtree",
		"SELECT COUNT(*) FROM sys_role_menu rm JOIN sys_role r ON r.role_id = rm.role_id "+
			"JOIN sys_menu m ON m.menu_id = rm.menu_id "+
			"WHERE r.role_key = 'admin' AND (m.menu_id = 9600 OR m.paths LIKE '/0/9600/%')", 0)

	// 工作台三角色：改名总供应商 + 排序归拢 2/3/4
	assertCount("master_renamed",
		"SELECT COUNT(*) FROM sys_role WHERE role_key = 'nasub_portal_master' AND role_name = '总供应商' AND role_sort = 3", 1)
	assertCount("portal_sort",
		"SELECT COUNT(*) FROM sys_role WHERE role_key = 'nasub_portal' AND role_sort = 2", 1)
	assertCount("sub_sort",
		"SELECT COUNT(*) FROM sys_role WHERE role_key = 'nasub_portal_sub' AND role_sort = 4", 1)

	// 供应商侧授权不受影响
	assertCount("portal_casbin",
		"SELECT COUNT(*) FROM casbin_rule WHERE v0 = 'nasub_portal' AND v1 = '/api/v1/nasub/channels'", 1)
	assertCount("portal_menu_9601",
		"SELECT COUNT(*) FROM sys_role_menu rm JOIN sys_role r ON r.role_id = rm.role_id "+
			"WHERE r.role_key = 'nasub_portal' AND rm.menu_id = 9601", 1)
}
