package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

// 结算记录页收窄为供应商专用：子供应商的 sys_role_menu 授权与 casbin 策
// 略行摘除，供应商的授权/策略不动；重放幂等（行不在即零行）。
func TestNasubPortalSettlementsSupplierOnlyMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	// sys_role_menu 是 SysRole 的 many2many 连接表，AutoMigrate 一并建出
	if err := db.AutoMigrate(&adminmodels.SysMenu{}, &adminmodels.SysRole{}, &common.Migration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS casbin_rule (
		id INTEGER PRIMARY KEY AUTOINCREMENT, ptype TEXT, v0 TEXT, v1 TEXT, v2 TEXT, v3 TEXT, v4 TEXT, v5 TEXT)`).Error; err != nil {
		t.Fatalf("casbin table: %v", err)
	}

	// 1848000000000 的产物：菜单行 + 两角色授权 + 两角色策略，全都在库里
	if err := db.Create(&adminmodels.SysMenu{MenuId: nasubPortalSettlementsSupplierOnlyMenu, MenuName: "NaSubPortalSettlements",
		Title: "结算记录", MenuType: "C"}).Error; err != nil {
		t.Fatalf("seed menu: %v", err)
	}
	portal := adminmodels.SysRole{RoleId: 8, RoleKey: models.RoleKeyPortal, RoleName: "供应商"}
	sub := adminmodels.SysRole{RoleId: 9, RoleKey: models.RoleKeyPortalSub, RoleName: "子供应商"}
	for _, role := range []adminmodels.SysRole{portal, sub} {
		if err := db.Create(&role).Error; err != nil {
			t.Fatalf("seed role %s: %v", role.RoleKey, err)
		}
		if err := db.Exec("INSERT INTO sys_role_menu (role_id, menu_id) VALUES (?, ?)", role.RoleId, nasubPortalSettlementsSupplierOnlyMenu).Error; err != nil {
			t.Fatalf("seed role menu: %v", err)
		}
		for _, path := range nasubPortalSettlementsSupplierOnlyPaths {
			if err := db.Exec("INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) VALUES ('p', ?, ?, 'GET', '', '', '')", role.RoleKey, path).Error; err != nil {
				t.Fatalf("seed casbin: %v", err)
			}
		}
	}

	const version = "1872000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1872000000000NasubPortalSettlementsSupplierOnly(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}

	run("first")

	grants := func(roleId int) int64 {
		t.Helper()
		var n int64
		if err := db.Table("sys_role_menu").
			Where("role_id = ? AND menu_id = ?", roleId, nasubPortalSettlementsSupplierOnlyMenu).
			Count(&n).Error; err != nil {
			t.Fatalf("count grants: %v", err)
		}
		return n
	}
	policies := func(roleKey string) int64 {
		t.Helper()
		var n int64
		if err := db.Table("casbin_rule").
			Where("ptype = 'p' AND v0 = ? AND v1 IN ?", roleKey, nasubPortalSettlementsSupplierOnlyPaths).
			Count(&n).Error; err != nil {
			t.Fatalf("count policies: %v", err)
		}
		return n
	}

	// 子供应商：菜单授权与 API 策略都摘干净；供应商：一行授权、两条策略原样
	if got := grants(sub.RoleId); got != 0 {
		t.Fatalf("sub grants = %d, want 0", got)
	}
	if got := policies(models.RoleKeyPortalSub); got != 0 {
		t.Fatalf("sub policies = %d, want 0", got)
	}
	if got := grants(portal.RoleId); got != 1 {
		t.Fatalf("portal grants = %d, want 1", got)
	}
	if got := policies(models.RoleKeyPortal); got != 2 {
		t.Fatalf("portal policies = %d, want 2", got)
	}

	// 重放：按行删除行不在即零行——先忘掉首跑的版本记录再跑一遍，不动
	// 供应商的行
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	if got := grants(portal.RoleId); got != 1 {
		t.Fatalf("portal grants after replay = %d, want 1", got)
	}
	if got := policies(models.RoleKeyPortal); got != 2 {
		t.Fatalf("portal policies after replay = %d, want 2", got)
	}
}
