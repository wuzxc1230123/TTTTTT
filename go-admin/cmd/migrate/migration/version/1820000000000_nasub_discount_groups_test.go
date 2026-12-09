package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

func openDiscountGroupEnv(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(
		&adminmodels.SysApi{}, &adminmodels.SysMenu{}, &adminmodels.SysRole{}, &common.Migration{},
		&models.DiscountGroup{}, &models.DiscountGroupItem{},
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

// 折扣分组迁移：两张表、六个接口、页面菜单 + 三枚按钮位与授权一次落齐，
// 重放无害。
func TestNasubDiscountGroupsMigration(t *testing.T) {
	db := openDiscountGroupEnv(t)
	const version = "1820000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1820000000000NasubDiscountGroups(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// ---- sys_api：六端点登记，路径 / handle / 动作各就各位 ----
	var apiCount int64
	if err := db.Model(&adminmodels.SysApi{}).Where("id IN ?",
		[]int{9620, 9621, 9622, 9623, 9624, 9625}).Count(&apiCount).Error; err != nil || apiCount != 6 {
		t.Fatalf("sys_api rows = %d (%v), want 6", apiCount, err)
	}
	var detailsSave adminmodels.SysApi
	if err := db.Where("id = ?", 9625).First(&detailsSave).Error; err != nil {
		t.Fatalf("details save api: %v", err)
	}
	if detailsSave.Path != "/api/v1/nasub/discount-groups/:id/details" || detailsSave.Action != "PUT" ||
		detailsSave.Handle != "go-admin/app/nasub/apis.DiscountGroups.SaveDetails" {
		t.Fatalf("details save api = %+v", detailsSave)
	}

	// ---- 菜单：页面 + 三枚按钮位，键控与路径正确 ----
	var page adminmodels.SysMenu
	if err := db.Where("menu_id = ?", nasubDiscountGroupMenu).First(&page).Error; err != nil {
		t.Fatalf("page menu: %v", err)
	}
	if page.MenuName != "NaSubAdminDiscountGroups" || page.Title != "折扣分组" ||
		page.Path != "/nasub/admin/discount-groups" || page.Component != "/nasub/admin/discount-groups/index" ||
		page.ParentId != nasubAdminOpsDir {
		t.Fatalf("page = %+v", page)
	}
	wantPerms := []string{"nasub:discountgroups:add", "nasub:discountgroups:status", "nasub:discountgroups:edit"}
	var btnCount int64
	if err := db.Model(&adminmodels.SysMenu{}).
		Where("menu_id IN ? AND permission IN ?",
			[]int{nasubDiscountGroupBtnBase, nasubDiscountGroupBtnBase + 1, nasubDiscountGroupBtnBase + 2}, wantPerms).
		Count(&btnCount).Error; err != nil || btnCount != 3 {
		t.Fatalf("buttons = %d (%v), want 3", btnCount, err)
	}

	// ---- 授权：admin 拿到页面与三枚按钮位 ----
	var admin adminmodels.SysRole
	if err := db.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
		t.Fatalf("admin role: %v", err)
	}
	ids := []int{nasubDiscountGroupMenu, nasubDiscountGroupBtnBase, nasubDiscountGroupBtnBase + 1, nasubDiscountGroupBtnBase + 2}
	var grants int64
	if err := db.Table("sys_role_menu").Where("role_id = ? AND menu_id IN ?", admin.RoleId, ids).
		Count(&grants).Error; err != nil || grants != 4 {
		t.Fatalf("grants = %d (%v), want 4", grants, err)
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
	if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubDiscountGroupMenu).Count(&replayPage).Error; err != nil || replayPage != 1 {
		t.Fatalf("replay page = %d (%v), want 1", replayPage, err)
	}
}
