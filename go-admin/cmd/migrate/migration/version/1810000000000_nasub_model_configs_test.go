package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

func openModelConfigEnv(t *testing.T) *gorm.DB {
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

// 模型配置迁移：建表、接口登记、菜单播种与授权一次落齐，重放无害
// （AutoMigrate / upsert / NOT EXISTS 授权的幂等口径）。
func TestNasubModelConfigsMigration(t *testing.T) {
	db := openModelConfigEnv(t)
	const version = "1810000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1810000000000NasubModelConfigs(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// ---- 业务表建齐（含复合唯一索引，类型间同名模型允许）----
	if !db.Migrator().HasTable(&models.ModelConfig{}) {
		t.Fatal("nasub_type_models missing")
	}
	row := &models.ModelConfig{ChannelType: "vertexai_claude", Name: "claude-opus-4-5", Enabled: true}
	if err := db.Create(row).Error; err != nil {
		t.Fatalf("insert row: %v", err)
	}
	if err := db.Create(&models.ModelConfig{ChannelType: "anthropic", Name: "claude-opus-4-5", Enabled: true}).Error; err != nil {
		t.Fatalf("same model in another type rejected: %v", err)
	}

	// ---- sys_api 三条登记 ----
	var apiCount int64
	if err := db.Model(&adminmodels.SysApi{}).
		Where("id IN ?", []int{9596, 9597, 9598}).Count(&apiCount).Error; err != nil || apiCount != 3 {
		t.Fatalf("sys_api rows = %d (%v), want 3", apiCount, err)
	}
	for _, path := range []string{"/api/v1/nasub/model-configs", "/api/v1/nasub/model-configs/status"} {
		var n int64
		if err := db.Model(&adminmodels.SysApi{}).Where("path = ?", path).Count(&n).Error; err != nil || n == 0 {
			t.Fatalf("sys_api path %s missing (%v)", path, err)
		}
	}

	// ---- 菜单：页面 + 两个按钮位，页面挂在配置与运维 9547 下 ----
	var page adminmodels.SysMenu
	if err := db.Where("menu_id = ?", 9545).First(&page).Error; err != nil {
		t.Fatalf("page menu: %v", err)
	}
	if page.MenuName != "NaSubAdminModels" || page.ParentId != nasubAdminOpsDir || page.Component != "/nasub/admin/models/index" {
		t.Fatalf("page menu = %+v", page)
	}
	var btnCount int64
	if err := db.Model(&adminmodels.SysMenu{}).
		Where("menu_id IN ? AND permission IN ?", []int{9552, 9553}, []string{"nasub:models:add", "nasub:models:status"}).
		Count(&btnCount).Error; err != nil || btnCount != 2 {
		t.Fatalf("button menus = %d (%v), want 2", btnCount, err)
	}

	// ---- 授权：admin 角色拿到页面与按钮位 ----
	var admin adminmodels.SysRole
	if err := db.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
		t.Fatalf("admin role: %v", err)
	}
	var grantCount int64
	if err := db.Table("sys_role_menu").
		Where("role_id = ? AND menu_id IN ?", admin.RoleId, []int{9545, 9552, 9553}).
		Count(&grantCount).Error; err != nil || grantCount != 3 {
		t.Fatalf("grants = %d (%v), want 3", grantCount, err)
	}

	// ---- 重放：记录被拿走后再跑一遍，结果不变 ----
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var replayCounts [3]int64
	if err := db.Model(&adminmodels.SysApi{}).Where("id IN ?", []int{9596, 9597, 9598}).Count(&replayCounts[0]).Error; err != nil {
		t.Fatalf("replay sys_api count: %v", err)
	}
	if replayCounts[0] != 3 {
		t.Fatalf("replay sys_api = %d, want 3", replayCounts[0])
	}
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", 9545).Count(&replayCounts[1]).Error; err != nil || replayCounts[1] != 1 {
		t.Fatalf("replay page menu = %d (%v), want 1", replayCounts[1], err)
	}
	if err := db.Table("sys_role_menu").
		Where("role_id = ? AND menu_id IN ?", admin.RoleId, []int{9545, 9552, 9553}).
		Count(&replayCounts[2]).Error; err != nil || replayCounts[2] != 3 {
		t.Fatalf("replay grants = %d (%v), want 3", replayCounts[2], err)
	}
}
