package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

func openSiteEnv(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	// sys_role_menu 没有独立模型——SysRole 的 many2many 连接表，
	// AutoMigrate(SysRole) 时一并建出，测试直接按表名查
	if err := db.AutoMigrate(
		&adminmodels.SysApi{}, &adminmodels.SysMenu{}, &adminmodels.SysRole{}, &common.Migration{},
	); err != nil {
		t.Fatalf("migrate base: %v", err)
	}
	if err := db.Create(&adminmodels.SysRole{RoleKey: "admin", RoleName: "管理员"}).Error; err != nil {
		t.Fatalf("seed admin role: %v", err)
	}
	return db
}

// 站点管理迁移：建表、接口登记、菜单播种与授权一次落齐，重放无害
// （AutoMigrate / upsert / NOT EXISTS 授权的幂等口径）。
func TestNasubSitesMigration(t *testing.T) {
	db := openSiteEnv(t)
	const version = "1811500000000"
	run := func(stage string) {
		t.Helper()
		if err := _1811500000000NasubSites(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// ---- 业务表建齐（名称与地址各自唯一）----
	if !db.Migrator().HasTable(&models.Site{}) {
		t.Fatal("nasub_site missing")
	}
	if err := db.Create(&models.Site{Name: "站点A", BaseUrl: "https://a.example.com", Platform: models.PlatformNewAPIToken, Enabled: true}).Error; err != nil {
		t.Fatalf("insert row: %v", err)
	}
	if err := db.Create(&models.Site{Name: "站点A", BaseUrl: "https://b.example.com", Platform: models.PlatformNewAPILogin, Enabled: true}).Error; err == nil {
		t.Fatal("duplicate name accepted")
	}
	if err := db.Create(&models.Site{Name: "站点B", BaseUrl: "https://a.example.com", Platform: models.PlatformNewAPIToken, Enabled: true}).Error; err == nil {
		t.Fatal("duplicate base_url accepted")
	}

	// ---- sys_api 五条登记 ----
	wantApiIds := []int{9599, 9600, 9601, 9602, 9603}
	var apiCount int64
	if err := db.Model(&adminmodels.SysApi{}).Where("id IN ?", wantApiIds).Count(&apiCount).Error; err != nil || apiCount != 5 {
		t.Fatalf("sys_api rows = %d (%v), want 5", apiCount, err)
	}
	for _, path := range []string{"/api/v1/nasub/sites", "/api/v1/nasub/sites/:id/status", "/api/v1/nasub/sites/:id/test"} {
		var n int64
		if err := db.Model(&adminmodels.SysApi{}).Where("path = ?", path).Count(&n).Error; err != nil || n == 0 {
			t.Fatalf("sys_api path %s missing (%v)", path, err)
		}
	}

	// ---- 菜单：页面 + 四个按钮位，页面挂在配置与运维 9547 下 ----
	var page adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubSiteMenu).First(&page).Error; err != nil {
		t.Fatalf("page menu: %v", err)
	}
	if page.MenuName != "NaSubAdminSites" || page.ParentId != nasubAdminOpsDir || page.Component != "/nasub/admin/sites/index" {
		t.Fatalf("page menu = %+v", page)
	}
	wantPerms := []string{"nasub:sites:add", "nasub:sites:edit", "nasub:sites:status", "nasub:sites:test"}
	var btnCount int64
	if err := db.Model(&adminmodels.SysMenu{}).
		Where("menu_id IN ? AND permission IN ?", []int{9554, 9555, 9556, 9557}, wantPerms).
		Count(&btnCount).Error; err != nil || btnCount != 4 {
		t.Fatalf("button menus = %d (%v), want 4", btnCount, err)
	}

	// ---- 授权：admin 角色拿到页面与按钮位 ----
	var admin adminmodels.SysRole
	if err := db.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
		t.Fatalf("admin role: %v", err)
	}
	menuIDs := []int{nasubSiteMenu, 9554, 9555, 9556, 9557}
	var grantCount int64
	if err := db.Table("sys_role_menu").
		Where("role_id = ? AND menu_id IN ?", admin.RoleId, menuIDs).
		Count(&grantCount).Error; err != nil || grantCount != 5 {
		t.Fatalf("grants = %d (%v), want 5", grantCount, err)
	}

	// ---- 重放：记录被拿走后再跑一遍，结果不变 ----
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var replayCounts [3]int64
	if err := db.Model(&adminmodels.SysApi{}).Where("id IN ?", wantApiIds).Count(&replayCounts[0]).Error; err != nil {
		t.Fatalf("replay sys_api count: %v", err)
	}
	if replayCounts[0] != 5 {
		t.Fatalf("replay sys_api = %d, want 5", replayCounts[0])
	}
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubSiteMenu).Count(&replayCounts[1]).Error; err != nil || replayCounts[1] != 1 {
		t.Fatalf("replay page menu = %d (%v), want 1", replayCounts[1], err)
	}
	if err := db.Table("sys_role_menu").
		Where("role_id = ? AND menu_id IN ?", admin.RoleId, menuIDs).
		Count(&replayCounts[2]).Error; err != nil || replayCounts[2] != 5 {
		t.Fatalf("replay grants = %d (%v), want 5", replayCounts[2], err)
	}
}
