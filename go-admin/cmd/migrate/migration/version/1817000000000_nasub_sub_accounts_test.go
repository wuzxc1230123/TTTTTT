package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

func openSubAccountEnv(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(
		&adminmodels.SysApi{}, &adminmodels.SysMenu{}, &adminmodels.SysRole{}, &common.Migration{},
	); err != nil {
		t.Fatalf("migrate base: %v", err)
	}
	if err := db.Create(&adminmodels.SysRole{RoleKey: "admin", RoleName: "管理员"}).Error; err != nil {
		t.Fatalf("seed admin role: %v", err)
	}
	// 目录 9547 由 1809000000000 播种；这里直接补上，页面菜单才挂得上去
	dir := adminmodels.SysMenu{MenuId: nasubAdminOpsDir, MenuName: "NaSubAdminOpsDir",
		Title: "配置与运维", Path: "/nasub-ops", Paths: "/0/9547",
		MenuType: "M", ParentId: 0, Component: "Layout", Sort: 115, Visible: "0", IsFrame: "1"}
	if err := db.Create(&dir).Error; err != nil {
		t.Fatalf("seed ops dir: %v", err)
	}
	return db
}

// 子账号管理迁移：接口登记、菜单播种与授权一次落齐，重放无害。
func TestNasubSubAccountsMigration(t *testing.T) {
	db := openSubAccountEnv(t)
	const version = "1817000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1817000000000NasubSubAccounts(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// ---- sys_api 三条登记 ----
	wantApiIds := []int{9616, 9617, 9618}
	var apiCount int64
	if err := db.Model(&adminmodels.SysApi{}).Where("id IN ?", wantApiIds).Count(&apiCount).Error; err != nil || apiCount != 3 {
		t.Fatalf("sys_api rows = %d (%v), want 3", apiCount, err)
	}
	for _, path := range []string{"/api/v1/nasub/sub-accounts", "/api/v1/nasub/sub-accounts/:id/status"} {
		var n int64
		if err := db.Model(&adminmodels.SysApi{}).Where("path = ?", path).Count(&n).Error; err != nil || n == 0 {
			t.Fatalf("sys_api path %s missing (%v)", path, err)
		}
	}

	// ---- 菜单：页面 + 两个按钮位，页面挂在配置与运维 9547 下 ----
	var page adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubSubMenu).First(&page).Error; err != nil {
		t.Fatalf("page menu: %v", err)
	}
	if page.MenuName != "NaSubAdminSubAccounts" || page.ParentId != nasubAdminOpsDir || page.Component != "/nasub/admin/sub-accounts/index" {
		t.Fatalf("page menu = %+v", page)
	}
	wantPerms := []string{"nasub:subaccounts:add", "nasub:subaccounts:status"}
	var btnCount int64
	if err := db.Model(&adminmodels.SysMenu{}).
		Where("menu_id IN ? AND permission IN ?", []int{9565, 9566}, wantPerms).
		Count(&btnCount).Error; err != nil || btnCount != 2 {
		t.Fatalf("button menus = %d (%v), want 2", btnCount, err)
	}

	// ---- 授权：admin 角色拿到页面与按钮位 ----
	var admin adminmodels.SysRole
	if err := db.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
		t.Fatalf("admin role: %v", err)
	}
	menuIDs := []int{nasubSubMenu, 9565, 9566}
	var grantCount int64
	if err := db.Table("sys_role_menu").
		Where("role_id = ? AND menu_id IN ?", admin.RoleId, menuIDs).
		Count(&grantCount).Error; err != nil || grantCount != 3 {
		t.Fatalf("grants = %d (%v), want 3", grantCount, err)
	}

	// ---- 重放：记录被拿走后再跑一遍，结果不变 ----
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var replayApi, replayMenu, replayGrant int64
	if err := db.Model(&adminmodels.SysApi{}).Where("id IN ?", wantApiIds).Count(&replayApi).Error; err != nil || replayApi != 3 {
		t.Fatalf("replay sys_api = %d (%v), want 3", replayApi, err)
	}
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubSubMenu).Count(&replayMenu).Error; err != nil || replayMenu != 1 {
		t.Fatalf("replay page menu = %d (%v), want 1", replayMenu, err)
	}
	if err := db.Table("sys_role_menu").
		Where("role_id = ? AND menu_id IN ?", admin.RoleId, menuIDs).
		Count(&replayGrant).Error; err != nil || replayGrant != 3 {
		t.Fatalf("replay grants = %d (%v), want 3", replayGrant, err)
	}
}
