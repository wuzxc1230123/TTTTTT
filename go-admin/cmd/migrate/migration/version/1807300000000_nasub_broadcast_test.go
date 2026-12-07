package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

func openBroadcastTables(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&adminmodels.SysRole{}, &adminmodels.SysMenu{}, &adminmodels.SysApi{},
		&common.Migration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Exec("CREATE TABLE casbin_rule (id INTEGER PRIMARY KEY AUTOINCREMENT, " +
		"ptype TEXT, v0 TEXT, v1 TEXT, v2 TEXT, v3 TEXT, v4 TEXT, v5 TEXT)").Error; err != nil {
		t.Fatalf("create casbin_rule: %v", err)
	}
	return db
}

// 迁移后：表/接口/菜单/按钮位就位，admin 拿菜单面，工作台三角色拿 active
// GET；按钮位权限串、页面归属（配置与运维组内）与既有去重图标口径各就各
// 位。图标不重复的整表断言在 1807200000000 的测试里，这里只查本页自己。
func TestBroadcastMigrationSeedsEverything(t *testing.T) {
	db := openBroadcastTables(t)
	seedIconRegressionRoles(t, db)

	if err := _1807300000000NasubBroadcast(db, "1807300000000"); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// 页面：配置与运维组内，图标 message，路由名即组件名。
	var page adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubBroadcastMenu).First(&page).Error; err != nil {
		t.Fatalf("read page: %v", err)
	}
	if page.MenuType != "C" || page.ParentId != nasubAdminOpsDir || page.Sort != 8 ||
		page.MenuName != "NaSubAdminBroadcasts" || page.Icon != "message" ||
		page.Path != "/nasub/admin/broadcasts" || page.Component != "/nasub/admin/broadcasts/index" {
		t.Fatalf("page = %+v", page)
	}
	if page.Paths != "/0/9547/9544" {
		t.Fatalf("page paths = %q", page.Paths)
	}

	// 四个按钮位挂页下，权限串齐。
	var buttons []adminmodels.SysMenu
	if err := db.Where("parent_id = ?", nasubBroadcastMenu).Order("menu_id").Find(&buttons).Error; err != nil {
		t.Fatalf("read buttons: %v", err)
	}
	wantPerms := []string{"nasub:broadcasts:add", "nasub:broadcasts:edit", "nasub:broadcasts:status", "nasub:broadcasts:remove"}
	if len(buttons) != len(wantPerms) {
		t.Fatalf("buttons = %d, want %d", len(buttons), len(wantPerms))
	}
	for i, b := range buttons {
		if b.Permission != wantPerms[i] || b.MenuType != "F" {
			t.Fatalf("button %d = %q %s", b.MenuId, b.Permission, b.MenuType)
		}
	}

	// 六条接口登记。
	var apis []adminmodels.SysApi
	if err := db.Where("id >= ? AND id < ?", nasubBroadcastApiBase, nasubBroadcastApiBase+6).Order("id").Find(&apis).Error; err != nil {
		t.Fatalf("read apis: %v", err)
	}
	if len(apis) != 6 {
		t.Fatalf("apis = %d, want 6", len(apis))
	}

	// admin 拿页面与全部按钮位。
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM sys_role_menu rm JOIN sys_role r ON r.role_id = rm.role_id "+
		"WHERE r.role_key = 'admin' AND rm.menu_id IN (?, ?, ?, ?, ?)",
		nasubBroadcastMenu, nasubBroadcastBtnBase, nasubBroadcastBtnBase+1, nasubBroadcastBtnBase+2, nasubBroadcastBtnBase+3).Scan(&n).Error; err != nil {
		t.Fatalf("count admin grants: %v", err)
	}
	if n != 5 {
		t.Fatalf("admin grants = %d, want 5", n)
	}

	// 工作台三角色各一条 active GET 策略。
	if err := db.Raw("SELECT COUNT(*) FROM casbin_rule WHERE ptype='p' AND v1=? AND v2='GET'",
		"/api/v1/nasub/broadcasts/active").Scan(&n).Error; err != nil {
		t.Fatalf("count casbin: %v", err)
	}
	if n != 3 {
		t.Fatalf("active GET policies = %d, want 3", n)
	}

	// 建表：nasub_broadcast 可写。
	if err := db.Create(&models.Broadcast{Title: "t", Enabled: true}).Error; err != nil {
		t.Fatalf("write broadcast: %v", err)
	}
}

// 重放幂等：同一迁移跑两遍，行集不变。
func TestBroadcastMigrationIsIdempotent(t *testing.T) {
	db := openBroadcastTables(t)
	seedIconRegressionRoles(t, db)
	const version = "1807300000000"
	for _, run := range []string{"first", "replay"} {
		if run == "replay" {
			if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
				t.Fatalf("forget the first run: %v", err)
			}
		}
		if err := _1807300000000NasubBroadcast(db, version); err != nil {
			t.Fatalf("%s run: %v", run, err)
		}
	}
	var pages, grants, policies int64
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubBroadcastMenu).Count(&pages).Error; err != nil {
		t.Fatalf("count pages: %v", err)
	}
	if pages != 1 {
		t.Fatalf("page rows = %d, want 1", pages)
	}
	if err := db.Raw("SELECT COUNT(*) FROM sys_role_menu WHERE menu_id = ?", nasubBroadcastMenu).Scan(&grants).Error; err != nil {
		t.Fatalf("count grants: %v", err)
	}
	if grants != 1 {
		t.Fatalf("page grants = %d, want 1", grants)
	}
	if err := db.Raw("SELECT COUNT(*) FROM casbin_rule WHERE v1 = ?", "/api/v1/nasub/broadcasts/active").Scan(&policies).Error; err != nil {
		t.Fatalf("count policies: %v", err)
	}
	if policies != 3 {
		t.Fatalf("active policies = %d, want 3", policies)
	}
}

// seedIconRegressionRoles 建四角色（admin 与工作台三模板），菜单/接口/授权
// 断言都要用。
func seedIconRegressionRoles(t *testing.T, db *gorm.DB) {
	t.Helper()
	roles := []adminmodels.SysRole{
		{RoleName: "系统管理员", RoleKey: "admin", RoleSort: 1},
		{RoleName: "供应商", RoleKey: roleNasubPortal, RoleSort: 2},
		{RoleName: "总供应商", RoleKey: roleNasubPortalMaster, RoleSort: 3},
		{RoleName: "子供应商", RoleKey: roleNasubPortalSub, RoleSort: 4},
	}
	if err := db.Create(&roles).Error; err != nil {
		t.Fatalf("seed roles: %v", err)
	}
}
