package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

// 工作台「请求日志」播种：sys_api 9656、casbin 两角色 × GET、菜单 9587
// 与授权，重放幂等，角色未播种零行通过，目录缺行响亮失败。
func TestNasubPortalLogsMenuMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	// sys_role_menu 是 SysRole 的 many2many 连接表，AutoMigrate 一并建出
	if err := db.AutoMigrate(&adminmodels.SysMenu{}, &adminmodels.SysRole{}, &adminmodels.SysApi{}, &common.Migration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// casbin_rule 由运行时的 gorm adapter 建，测试库里手工建同形表
	if err := db.Exec(`CREATE TABLE casbin_rule (id integer primary key autoincrement,
		ptype text, v0 text, v1 text, v2 text, v3 text, v4 text, v5 text)`).Error; err != nil {
		t.Fatalf("create casbin_rule: %v", err)
	}
	// 渠道目录由 1831000000000 播种；缺行说明迁移链断裂
	if err := db.Create(&adminmodels.SysMenu{MenuId: nasubChannelDir, MenuName: "NaSubChannelDir", Title: "渠道", MenuType: "M"}).Error; err != nil {
		t.Fatalf("seed channel dir: %v", err)
	}
	portal := adminmodels.SysRole{RoleKey: "nasub_portal", RoleName: "供应商"}
	portalSub := adminmodels.SysRole{RoleKey: "nasub_portal_sub", RoleName: "子供应商"}
	for _, r := range []*adminmodels.SysRole{&portal, &portalSub} {
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("seed role %s: %v", r.RoleKey, err)
		}
	}

	const version = "1844000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1844000000000NasubPortalLogsMenu(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	var page adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubPortalLogsMenu).First(&page).Error; err != nil {
		t.Fatalf("page menu: %v", err)
	}
	if page.MenuName != "NaSubPortalRequestLogs" || page.Title != "请求日志" ||
		page.ParentId != nasubChannelDir || page.Component != "/nasub/portal/logs/index" {
		t.Fatalf("page menu = %+v", page)
	}

	var apiRow adminmodels.SysApi
	if err := db.Where("id = ?", nasubPortalLogsApiBase).First(&apiRow).Error; err != nil {
		t.Fatalf("sys_api row: %v", err)
	}
	if apiRow.Path != "/api/v1/nasub/portal/logs" || apiRow.Action != "GET" {
		t.Fatalf("sys_api = %+v", apiRow)
	}

	policy := func(roleKey string) int64 {
		t.Helper()
		var n int64
		if err := db.Table("casbin_rule").
			Where("ptype = 'p' AND v0 = ? AND v1 = ? AND v2 = 'GET'", roleKey, "/api/v1/nasub/portal/logs").
			Count(&n).Error; err != nil {
			t.Fatalf("count casbin %s: %v", roleKey, err)
		}
		return n
	}
	if n := policy("nasub_portal"); n != 1 {
		t.Fatalf("nasub_portal policy = %d, want 1", n)
	}
	if n := policy("nasub_portal_sub"); n != 1 {
		t.Fatalf("nasub_portal_sub policy = %d, want 1", n)
	}

	grants := func() int64 {
		t.Helper()
		var n int64
		if err := db.Table("sys_role_menu").
			Where("menu_id = ?", nasubPortalLogsMenu).Count(&n).Error; err != nil {
			t.Fatalf("count grants: %v", err)
		}
		return n
	}
	if n := grants(); n != 2 {
		t.Fatalf("grants = %d, want 2", n)
	}

	// 重放：upsert 更新原行、策略与授权 NOT EXISTS，计数不变。
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var menuCount int64
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubPortalLogsMenu).Count(&menuCount).Error; err != nil || menuCount != 1 {
		t.Fatalf("replay menus = %d (%v), want 1", menuCount, err)
	}
	if n := policy("nasub_portal"); n != 1 {
		t.Fatalf("replay nasub_portal policy = %d, want 1", n)
	}
	if n := grants(); n != 2 {
		t.Fatalf("replay grants = %d, want 2", n)
	}
}

// 角色未播种（迁移链未跑全）：零行通过，版本照记——角色管理页可后补。
func TestNasubPortalLogsMenuMigrationWithoutRoles(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&adminmodels.SysMenu{}, &adminmodels.SysRole{}, &adminmodels.SysApi{}, &common.Migration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// casbin_rule 由运行时的 gorm adapter 建，测试库里手工建同形表
	if err := db.Exec(`CREATE TABLE casbin_rule (id integer primary key autoincrement,
		ptype text, v0 text, v1 text, v2 text, v3 text, v4 text, v5 text)`).Error; err != nil {
		t.Fatalf("create casbin_rule: %v", err)
	}
	if err := db.Create(&adminmodels.SysMenu{MenuId: nasubChannelDir, MenuName: "NaSubChannelDir", Title: "渠道", MenuType: "M"}).Error; err != nil {
		t.Fatalf("seed channel dir: %v", err)
	}

	if err := _1844000000000NasubPortalLogsMenu(db, "1844000000000"); err != nil {
		t.Fatalf("migrate without roles: %v", err)
	}
	var n int64
	if err := db.Table("casbin_rule").Count(&n).Error; err != nil || n != 0 {
		t.Fatalf("casbin rows = %d (%v), want 0", n, err)
	}
	if err := db.Table("sys_role_menu").Count(&n).Error; err != nil || n != 0 {
		t.Fatalf("grants = %d (%v), want 0", n, err)
	}
}

// 渠道目录行缺失（迁移链断裂）：响亮失败，不播孤儿菜单。
func TestNasubPortalLogsMenuMigrationWithoutDir(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&adminmodels.SysMenu{}, &adminmodels.SysRole{}, &adminmodels.SysApi{}, &common.Migration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// casbin_rule 由运行时的 gorm adapter 建，测试库里手工建同形表
	if err := db.Exec(`CREATE TABLE casbin_rule (id integer primary key autoincrement,
		ptype text, v0 text, v1 text, v2 text, v3 text, v4 text, v5 text)`).Error; err != nil {
		t.Fatalf("create casbin_rule: %v", err)
	}
	if err := db.Create(&adminmodels.SysRole{RoleKey: "nasub_portal", RoleName: "供应商"}).Error; err != nil {
		t.Fatalf("seed role: %v", err)
	}

	if err := _1844000000000NasubPortalLogsMenu(db, "1844000000000"); err == nil {
		t.Fatal("migrate without channel dir: want an error, got nil")
	}
}
