package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

func openSiteRuleEnv(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(
		&adminmodels.SysApi{}, &adminmodels.SysMenu{}, &adminmodels.SysRole{}, &common.Migration{},
		&models.Site{},
	); err != nil {
		t.Fatalf("migrate base: %v", err)
	}
	if err := db.Create(&adminmodels.SysRole{RoleKey: "admin", RoleName: "管理员"}).Error; err != nil {
		t.Fatalf("seed admin role: %v", err)
	}
	// 页面菜单 9546 由上一个迁移播种；这里直接补上，按钮位才挂得上去
	page := adminmodels.SysMenu{MenuId: nasubSiteMenu, MenuName: "NaSubAdminSites",
		Title: "站点管理", Path: "/nasub/admin/sites", Paths: "/0/9547/9546",
		MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/sites/index",
		Sort: 10, Visible: "0", IsFrame: "1"}
	if err := db.Create(&page).Error; err != nil {
		t.Fatalf("seed page menu: %v", err)
	}
	return db
}

// 推送规则迁移：建表补列、接口登记、按钮位与授权一次落齐，重放无害。
func TestNasubSitePushRulesMigration(t *testing.T) {
	db := openSiteRuleEnv(t)
	const version = "1813000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1813000000000NasubSitePushRules(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// ---- 业务表建齐（站点行补出分组缓存两列；规则表站点+分类唯一）----
	site := &models.Site{Name: "规则站", BaseUrl: "https://r.example.com", Platform: models.PlatformNewAPIToken, Enabled: true}
	if err := db.Create(site).Error; err != nil {
		t.Fatalf("insert site: %v", err)
	}
	if err := db.Create(&models.SitePushRule{SiteId: site.Id, ChannelType: "anthropic", GroupName: "default", Split: 1}).Error; err != nil {
		t.Fatalf("insert rule: %v", err)
	}
	if err := db.Create(&models.SitePushRule{SiteId: site.Id, ChannelType: "anthropic", GroupName: "vip", Split: 2}).Error; err == nil {
		t.Fatal("duplicate site+channel accepted")
	}

	// ---- sys_api 四条登记 ----
	wantApiIds := []int{9604, 9605, 9606, 9607}
	var apiCount int64
	if err := db.Model(&adminmodels.SysApi{}).Where("id IN ?", wantApiIds).Count(&apiCount).Error; err != nil || apiCount != 4 {
		t.Fatalf("sys_api rows = %d (%v), want 4", apiCount, err)
	}
	for _, path := range []string{"/api/v1/nasub/sites/:id/push-rules", "/api/v1/nasub/sites/:id/groups"} {
		var n int64
		if err := db.Model(&adminmodels.SysApi{}).Where("path = ?", path).Count(&n).Error; err != nil || n == 0 {
			t.Fatalf("sys_api path %s missing (%v)", path, err)
		}
	}

	// ---- 按钮位挂在站点管理页下 ----
	var btn adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubSiteRuleBtn).First(&btn).Error; err != nil {
		t.Fatalf("button menu: %v", err)
	}
	if btn.MenuName != "NaSubSitesRule" || btn.ParentId != nasubSiteMenu || btn.Permission != "nasub:sites:rule" {
		t.Fatalf("button menu = %+v", btn)
	}

	// ---- 授权：admin 拿到按钮位 ----
	var admin adminmodels.SysRole
	if err := db.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
		t.Fatalf("admin role: %v", err)
	}
	var grantCount int64
	if err := db.Table("sys_role_menu").
		Where("role_id = ? AND menu_id = ?", admin.RoleId, nasubSiteRuleBtn).
		Count(&grantCount).Error; err != nil || grantCount != 1 {
		t.Fatalf("grants = %d (%v), want 1", grantCount, err)
	}

	// ---- 重放：记录被拿走后再跑一遍，结果不变 ----
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var replayApi, replayMenu, replayGrant int64
	if err := db.Model(&adminmodels.SysApi{}).Where("id IN ?", wantApiIds).Count(&replayApi).Error; err != nil || replayApi != 4 {
		t.Fatalf("replay sys_api = %d (%v), want 4", replayApi, err)
	}
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubSiteRuleBtn).Count(&replayMenu).Error; err != nil || replayMenu != 1 {
		t.Fatalf("replay button = %d (%v), want 1", replayMenu, err)
	}
	if err := db.Table("sys_role_menu").
		Where("role_id = ? AND menu_id = ?", admin.RoleId, nasubSiteRuleBtn).
		Count(&replayGrant).Error; err != nil || replayGrant != 1 {
		t.Fatalf("replay grants = %d (%v), want 1", replayGrant, err)
	}
}
