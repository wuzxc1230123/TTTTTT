package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

func openSupplierEnv(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(
		&adminmodels.SysApi{}, &adminmodels.SysMenu{}, &adminmodels.SysRole{}, &common.Migration{},
		&models.PortalProfile{},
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

// 供应商迁移：档案补列、「供应商」角色回场、四个接口、页面菜单 + 三枚按钮
// 位与授权一次落齐，重放无害。
func TestNasubSuppliersMigration(t *testing.T) {
	db := openSupplierEnv(t)
	const version = "1827000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1827000000000NasubSuppliers(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// ---- 档案列：AutoMigrate 补出 discount_group_id ----
	type profileRow struct {
		DiscountGroupId int `gorm:"column:discount_group_id"`
	}
	var probe profileRow
	if err := db.Model(&models.PortalProfile{}).
		Select("discount_group_id").Scan(&probe).Error; err != nil {
		t.Fatalf("profile column: %v", err)
	}

	// ---- 角色：「供应商」回场（role_key = nasub_portal），不重播 ----
	var role adminmodels.SysRole
	if err := db.Where("role_key = ?", models.RoleKeyPortal).First(&role).Error; err != nil {
		t.Fatalf("supplier role: %v", err)
	}
	if role.RoleName != "供应商" || role.Status != "2" {
		t.Fatalf("role = %+v", role)
	}

	// ---- sys_api：四端点登记，路径 / handle / 动作各就各位 ----
	var apiCount int64
	if err := db.Model(&adminmodels.SysApi{}).Where("id IN ?",
		[]int{9632, 9633, 9634, 9635}).Count(&apiCount).Error; err != nil || apiCount != 4 {
		t.Fatalf("sys_api rows = %d (%v), want 4", apiCount, err)
	}
	var update adminmodels.SysApi
	if err := db.Where("id = ?", 9634).First(&update).Error; err != nil {
		t.Fatalf("update api: %v", err)
	}
	if update.Path != "/api/v1/nasub/suppliers/:id" || update.Action != "PUT" ||
		update.Handle != "go-admin/app/nasub/apis.Suppliers.Update" {
		t.Fatalf("update api = %+v", update)
	}

	// ---- 菜单：页面 + 三枚按钮位，键控与路径正确 ----
	var page adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubSuppliersMenu).First(&page).Error; err != nil {
		t.Fatalf("page menu: %v", err)
	}
	if page.MenuName != "NaSubAdminSuppliers" || page.Title != "供应商管理" ||
		page.Path != "/nasub/admin/suppliers" || page.Component != "/nasub/admin/suppliers/index" ||
		page.ParentId != nasubAdminOpsDir {
		t.Fatalf("page = %+v", page)
	}
	wantPerms := []string{"nasub:suppliers:add", "nasub:suppliers:status", "nasub:suppliers:edit"}
	var btnCount int64
	if err := db.Model(&adminmodels.SysMenu{}).
		Where("menu_id IN ? AND permission IN ?",
			[]int{nasubSuppliersBtnBase, nasubSuppliersBtnBase + 1, nasubSuppliersBtnBase + 2}, wantPerms).
		Count(&btnCount).Error; err != nil || btnCount != 3 {
		t.Fatalf("buttons = %d (%v), want 3", btnCount, err)
	}

	// ---- 授权：admin 拿到页面与三枚按钮位；「供应商」角色不带任何菜单 ----
	var admin adminmodels.SysRole
	if err := db.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
		t.Fatalf("admin role: %v", err)
	}
	ids := []int{nasubSuppliersMenu, nasubSuppliersBtnBase, nasubSuppliersBtnBase + 1, nasubSuppliersBtnBase + 2}
	var grants int64
	if err := db.Table("sys_role_menu").Where("role_id = ? AND menu_id IN ?", admin.RoleId, ids).
		Count(&grants).Error; err != nil || grants != 4 {
		t.Fatalf("grants = %d (%v), want 4", grants, err)
	}
	var supplierGrants int64
	if err := db.Table("sys_role_menu").Where("role_id = ?", role.RoleId).
		Count(&supplierGrants).Error; err != nil || supplierGrants != 0 {
		t.Fatalf("supplier role grants = %d (%v), want 0", supplierGrants, err)
	}

	// ---- 重放：记录被拿走后再跑一遍，结果不变 ----
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var replayGrants int64
	if err := db.Table("sys_role_menu").Where("role_id = ? AND menu_id IN ?", admin.RoleId, ids).
		Count(&replayGrants).Error; err != nil || replayGrants != 4 {
		t.Fatalf("replay grants = %d (%v), want 4", replayGrants, err)
	}
	var replayPage int64
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubSuppliersMenu).Count(&replayPage).Error; err != nil || replayPage != 1 {
		t.Fatalf("replay page = %d (%v), want 1", replayPage, err)
	}
	var replayRoles int64
	if err := db.Model(&adminmodels.SysRole{}).Where("role_key = ?", models.RoleKeyPortal).Count(&replayRoles).Error; err != nil || replayRoles != 1 {
		t.Fatalf("replay roles = %d (%v), want 1", replayRoles, err)
	}
}
