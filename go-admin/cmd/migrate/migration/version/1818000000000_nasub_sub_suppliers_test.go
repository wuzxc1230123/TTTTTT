package version

import (
	"strconv"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

func openSubSupplierEnv(t *testing.T) *gorm.DB {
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
	// 页面 9564 由 1817000000000 播种（「子账号管理」）；1818 只读它拿
	// Paths，不再重播同一号位
	page := adminmodels.SysMenu{MenuId: nasubSubMenu, MenuName: "NaSubAdminSubAccounts",
		Title: "子账号管理", Icon: "user", Path: "/nasub/admin/sub-accounts",
		Paths:    dir.Paths + "/9564",
		MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/sub-accounts/index",
		Sort: 12, Visible: "0", IsFrame: "1"}
	if err := db.Create(&page).Error; err != nil {
		t.Fatalf("seed sub-accounts page: %v", err)
	}
	return db
}

// 子供应商迁移：默认角色、接口登记与授权一次落齐（页面 9564 只读不动），
// 重放无害。
func TestNasubSubSuppliersMigration(t *testing.T) {
	db := openSubSupplierEnv(t)
	const version = "1818000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1818000000000NasubSubSuppliers(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// ---- 默认角色：子供应商（键 nasub_portal_sub），正常状态 ----
	var role adminmodels.SysRole
	if err := db.Where("role_key = ?", "nasub_portal_sub").First(&role).Error; err != nil {
		t.Fatalf("sub supplier role: %v", err)
	}
	if role.RoleName != "子供应商" || role.Status != "2" {
		t.Fatalf("role = %+v", role)
	}

	// ---- 页面菜单：1817 的行原样保留（改名归 1819000000000 的删旧建新）----
	var page adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubSubMenu).First(&page).Error; err != nil {
		t.Fatalf("page menu: %v", err)
	}
	if page.MenuName != "NaSubAdminSubAccounts" || page.Title != "子账号管理" || page.ParentId != nasubAdminOpsDir {
		t.Fatalf("page menu = %+v", page)
	}

	// ---- sys_api 四条：三个旧端点标题随口径，编辑端点 PUT /:id 在 9619 ----
	wantApiIds := []int{9616, 9617, 9618, 9619}
	var apiCount int64
	if err := db.Model(&adminmodels.SysApi{}).Where("id IN ?", wantApiIds).Count(&apiCount).Error; err != nil || apiCount != 4 {
		t.Fatalf("sys_api rows = %d (%v), want 4", apiCount, err)
	}
	var listApi adminmodels.SysApi
	if err := db.Where("id = ?", nasubSubApiBase).First(&listApi).Error; err != nil {
		t.Fatalf("list api: %v", err)
	}
	if listApi.Title != "子供应商清单" {
		t.Fatalf("list api title = %q", listApi.Title)
	}
	var editApi adminmodels.SysApi
	if err := db.Where("id = ?", nasubSubEditApi).First(&editApi).Error; err != nil {
		t.Fatalf("edit api: %v", err)
	}
	if editApi.Path != "/api/v1/nasub/sub-accounts/:id" || editApi.Action != "PUT" || editApi.Title != "编辑子供应商" {
		t.Fatalf("edit api = %+v", editApi)
	}

	// ---- 「编辑」按钮位：权限键 nasub:subaccounts:edit，挂在页面下，
	// Paths 接在只读拿到的页面行之后 ----
	var btn adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubSubEditBtn).First(&btn).Error; err != nil {
		t.Fatalf("edit button: %v", err)
	}
	if btn.MenuName != "NaSubSubAccountsEdit" || btn.Permission != "nasub:subaccounts:edit" || btn.ParentId != nasubSubMenu {
		t.Fatalf("edit button = %+v", btn)
	}
	if btn.Paths != page.Paths+"/"+strconv.Itoa(nasubSubEditBtn) {
		t.Fatalf("edit button paths = %q, want %q", btn.Paths, page.Paths+"/"+strconv.Itoa(nasubSubEditBtn))
	}

	// ---- 授权：admin 角色拿到页面与编辑按钮位 ----
	var admin adminmodels.SysRole
	if err := db.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
		t.Fatalf("admin role: %v", err)
	}
	menuIDs := []int{nasubSubMenu, nasubSubEditBtn}
	var grantCount int64
	if err := db.Table("sys_role_menu").
		Where("role_id = ? AND menu_id IN ?", admin.RoleId, menuIDs).
		Count(&grantCount).Error; err != nil || grantCount != 2 {
		t.Fatalf("grants = %d (%v), want 2", grantCount, err)
	}

	// ---- 重放：记录被拿走后再跑一遍，结果不变 ----
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var replayApi, replayMenu, replayGrant, replayRole int64
	if err := db.Model(&adminmodels.SysApi{}).Where("id IN ?", wantApiIds).Count(&replayApi).Error; err != nil || replayApi != 4 {
		t.Fatalf("replay sys_api = %d (%v), want 4", replayApi, err)
	}
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id IN ?", []int{nasubSubMenu, nasubSubEditBtn}).Count(&replayMenu).Error; err != nil || replayMenu != 2 {
		t.Fatalf("replay menus = %d (%v), want 2", replayMenu, err)
	}
	if err := db.Model(&adminmodels.SysRole{}).Where("role_key = ?", "nasub_portal_sub").Count(&replayRole).Error; err != nil || replayRole != 1 {
		t.Fatalf("replay role rows = %d (%v), want 1", replayRole, err)
	}
	if err := db.Table("sys_role_menu").
		Where("role_id = ? AND menu_id IN ?", admin.RoleId, menuIDs).
		Count(&replayGrant).Error; err != nil || replayGrant != 2 {
		t.Fatalf("replay grants = %d (%v), want 2", replayGrant, err)
	}
}
