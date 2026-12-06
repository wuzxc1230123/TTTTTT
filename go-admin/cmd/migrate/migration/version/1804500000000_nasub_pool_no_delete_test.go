package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

func openPoolNoDeleteTables(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&adminmodels.SysApi{}, &adminmodels.SysMenu{}, &adminmodels.SysRole{}, &casbinRuleRow{}, &common.Migration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// 种子形状照抄 1794997549097_nasub_menu：站点页挂全部接口（含 DELETE），
// 四个按钮，角色授权与两条角色的 Casbin 策略——删除能力谁授过都要收回。
func seedPoolNoDelete(t *testing.T, db *gorm.DB) {
	t.Helper()
	apis := []adminmodels.SysApi{
		{Id: 9501, Handle: "go-admin/app/nasub/apis.Pools.GetPage", Path: "/api/v1/nasub/pools", Action: "GET"},
		{Id: 9502, Handle: "go-admin/app/nasub/apis.Pools.Get", Path: "/api/v1/nasub/pools/:id", Action: "GET"},
		{Id: 9504, Handle: "go-admin/app/nasub/apis.Pools.Update", Path: "/api/v1/nasub/pools/:id", Action: "PUT"},
		{Id: 9505, Handle: "go-admin/app/nasub/apis.Pools.Remove", Title: "删站点", Path: "/api/v1/nasub/pools/:id", Action: "DELETE"},
		{Id: 9506, Handle: "go-admin/app/nasub/apis.Pools.Test", Path: "/api/v1/nasub/pools/test", Action: "POST"},
	}
	if err := db.Create(&apis).Error; err != nil {
		t.Fatalf("seed apis: %v", err)
	}
	page := adminmodels.SysMenu{MenuId: 9501, MenuName: "NaSubPools", Title: "站点管理", MenuType: "C", ParentId: 9500}
	if err := db.Create(&page).Error; err != nil {
		t.Fatalf("seed page: %v", err)
	}
	// 关联行手插：gorm Create 会连着重插已持久化的 SysApi 行。
	for _, a := range apis {
		if err := db.Exec(
			"INSERT INTO sys_menu_api_rule (sys_menu_menu_id, sys_api_id) VALUES (?, ?)", page.MenuId, a.Id,
		).Error; err != nil {
			t.Fatalf("seed join: %v", err)
		}
	}
	buttons := []adminmodels.SysMenu{
		{MenuId: 9502, MenuName: "NaSubPoolsAdd", MenuType: "F", ParentId: 9501},
		{MenuId: 9503, MenuName: "NaSubPoolsEdit", MenuType: "F", ParentId: 9501},
		{MenuId: 9504, MenuName: "NaSubPoolsDelete", MenuType: "F", ParentId: 9501, Permission: "nasub:pools:delete"},
		{MenuId: 9505, MenuName: "NaSubPoolsTest", MenuType: "F", ParentId: 9501},
	}
	if err := db.Create(&buttons).Error; err != nil {
		t.Fatalf("seed buttons: %v", err)
	}
	for _, mid := range []int{9501, 9502, 9503, 9504, 9505} {
		if err := db.Exec(
			"INSERT INTO sys_role_menu (role_id, menu_id) VALUES (?, ?)", 7, mid,
		).Error; err != nil {
			t.Fatalf("seed role_menu: %v", err)
		}
	}
	policies := []casbinRuleRow{
		{Ptype: "p", V0: "nasub_super", V1: "/api/v1/nasub/pools", V2: "GET"},
		{Ptype: "p", V0: "nasub_super", V1: "/api/v1/nasub/pools/:id", V2: "PUT"},
		{Ptype: "p", V0: "nasub_super", V1: "/api/v1/nasub/pools/:id", V2: "DELETE"},
		{Ptype: "p", V0: "another_role", V1: "/api/v1/nasub/pools/:id", V2: "DELETE"},
		{Ptype: "p", V0: "nasub_super", V1: "/api/v1/nasub/pools/test", V2: "POST"},
	}
	if err := db.Create(&policies).Error; err != nil {
		t.Fatalf("seed casbin: %v", err)
	}
}

func TestNasubPoolNoDeleteRemovesTheDanglingPermission(t *testing.T) {
	db := openPoolNoDeleteTables(t)
	seedPoolNoDelete(t, db)
	const version = "1804500000000"
	run := func(stage string) {
		t.Helper()
		if err := _1804500000000NasubPoolNoDelete(db, version); err != nil {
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
	assert := func(stage string) {
		t.Helper()
		// 删除接口没了，同路径的 GET/PUT 与其他接口都在。
		assertCount(stage, "SELECT COUNT(*) FROM sys_api WHERE action = 'DELETE' AND path = '/api/v1/nasub/pools/:id'", 0)
		assertCount(stage, "SELECT COUNT(*) FROM sys_api", 4)
		// 接口与菜单的关联行：DELETE 的没了，其余还在。
		assertCount(stage, "SELECT COUNT(*) FROM sys_menu_api_rule WHERE sys_api_id = 9505", 0)
		assertCount(stage, "SELECT COUNT(*) FROM sys_menu_api_rule", 4)
		// 权限树上的「删除」按钮没了，页面与其余按钮都在。
		assertCount(stage, "SELECT COUNT(*) FROM sys_menu WHERE menu_name = 'NaSubPoolsDelete'", 0)
		assertCount(stage, "SELECT COUNT(*) FROM sys_menu", 4)
		// 角色授权只剩页面与四个按钮中的三个。
		assertCount(stage, "SELECT COUNT(*) FROM sys_role_menu", 4)
		assertCount(stage, "SELECT COUNT(*) FROM sys_role_menu WHERE menu_id = 9504", 0)
		// 谁授过的 DELETE 策略都收回，其余策略不动。
		assertCount(stage, "SELECT COUNT(*) FROM casbin_rule WHERE v2 = 'DELETE'", 0)
		assertCount(stage, "SELECT COUNT(*) FROM casbin_rule", 3)
	}
	assert("first")

	// The runner never calls an applied version again (sys_migration.version
	// is unique); replaying the body says whether it would be safe if it did.
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	assert("replay")

	var applied int64
	if err := db.Model(&common.Migration{}).Where("version = ?", version).Count(&applied).Error; err != nil {
		t.Fatalf("count migrations: %v", err)
	}
	if applied != 1 {
		t.Fatalf("migration recorded %d times, want exactly one row", applied)
	}
}
