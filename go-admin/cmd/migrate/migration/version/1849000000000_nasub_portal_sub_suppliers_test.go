package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

func openPortalSubSuppliersEnv(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(
		&adminmodels.SysApi{}, &adminmodels.SysMenu{}, &adminmodels.SysRole{},
		&adminmodels.SysUser{}, &models.PortalProfile{}, &common.Migration{},
	); err != nil {
		t.Fatalf("migrate base: %v", err)
	}
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS casbin_rule (
		id INTEGER PRIMARY KEY AUTOINCREMENT, ptype TEXT, v0 TEXT, v1 TEXT, v2 TEXT, v3 TEXT, v4 TEXT, v5 TEXT)`).Error; err != nil {
		t.Fatalf("casbin table: %v", err)
	}
	db.Create(&adminmodels.SysRole{RoleId: 8, RoleName: "供应商", RoleKey: models.RoleKeyPortal})
	db.Create(&adminmodels.SysRole{RoleId: 9, RoleName: "子供应商", RoleKey: models.RoleKeyPortalSub})
	// 渠道目录由 1831000000000 播种；这里直接补上，页面菜单才挂得上去
	dir := adminmodels.SysMenu{MenuId: nasubChannelDir, MenuName: "NaSubChannelDir",
		Title: "渠道", Path: "/nasub-portal", Paths: "/0/9584",
		MenuType: "M", ParentId: 0, Component: "Layout", Sort: 120, Visible: "0", IsFrame: "1"}
	db.Create(&dir)
	return db
}

// 工作台「子供应商」迁移：四个端点、供应商角色 casbin 策略、渠道目录下的
// 页面与授权、存量子账号补档一次落齐，重放无害。
func TestNasubPortalSubSuppliersMigration(t *testing.T) {
	db := openPortalSubSuppliersEnv(t)
	// 存量形态：一个挂子供应商角色但无档案的账号（补档对象）+ 一个已有档
	// 案的（不动）
	db.Create(&adminmodels.SysUser{UserId: 31, Username: "legacy_sub", Password: "x", RoleId: 9, Status: "2"})
	db.Create(&adminmodels.SysUser{UserId: 32, Username: "has_profile", Password: "x", RoleId: 9, Status: "2"})
	db.Create(&models.PortalProfile{UserId: 32, Level: models.LevelSub, DiscountGroupId: 3})

	const version = "1849000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1849000000000NasubPortalSubSuppliers(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// ---- sys_api：四端点 ----
	var apiRows int64
	db.Model(&adminmodels.SysApi{}).Where("id BETWEEN ? AND ?", nasubPortalSubApiBase, nasubPortalSubApiBase+3).Count(&apiRows)
	if apiRows != 4 {
		t.Fatalf("sys_api rows = %d, want 4", apiRows)
	}

	// ---- casbin：供应商角色 × 四条策略 ----
	var policies int64
	db.Table("casbin_rule").Where("ptype = 'p' AND v0 = ?", models.RoleKeyPortal).Count(&policies)
	if policies != 4 {
		t.Fatalf("casbin policies = %d, want 4", policies)
	}
	// 子供应商角色不播（子账号不再往下发展）
	var subPolicies int64
	db.Table("casbin_rule").Where("ptype = 'p' AND v0 = ?", models.RoleKeyPortalSub).Count(&subPolicies)
	if subPolicies != 0 {
		t.Fatalf("sub role policies = %d, want 0", subPolicies)
	}

	// ---- 菜单：页面挂渠道目录 ----
	var page adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubPortalSubSuppliersMenu).First(&page).Error; err != nil {
		t.Fatalf("page menu: %v", err)
	}
	if page.MenuName != "NaSubPortalSubSuppliers" || page.Title != "子供应商" ||
		page.Path != "/nasub/portal/sub-suppliers" || page.Component != "/nasub/portal/sub-suppliers/index" ||
		page.ParentId != nasubChannelDir {
		t.Fatalf("page = %+v", page)
	}

	// ---- 授权：只有供应商角色拿到页面 ----
	var grants int64
	db.Table("sys_role_menu").Where("menu_id = ?", nasubPortalSubSuppliersMenu).Count(&grants)
	if grants != 1 {
		t.Fatalf("grants = %d, want 1（仅供应商）", grants)
	}

	// ---- 补档：缺档的 31 补上 Level 3；已有档的 32 原样（分组 3 不动）----
	var backfilled models.PortalProfile
	if err := db.First(&backfilled, "user_id = ?", 31).Error; err != nil {
		t.Fatalf("legacy sub not backfilled (workbench guard would 403): %v", err)
	}
	if backfilled.Level != models.LevelSub || backfilled.DiscountGroupId != 0 {
		t.Fatalf("backfilled profile = %+v", backfilled)
	}
	var kept models.PortalProfile
	db.First(&kept, "user_id = ?", 32)
	if kept.DiscountGroupId != 3 {
		t.Fatalf("existing profile touched: %+v", kept)
	}

	// ---- 重放幂等：计数不涨、补档不重复 ----
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var profiles int64
	db.Model(&models.PortalProfile{}).Where("user_id IN ?", []int{31, 32}).Count(&profiles)
	db.Table("casbin_rule").Where("ptype = 'p' AND v0 = ?", models.RoleKeyPortal).Count(&policies)
	if profiles != 2 || policies != 4 {
		t.Fatalf("replay: profiles = %d policies = %d, want 2 / 4", profiles, policies)
	}
}
