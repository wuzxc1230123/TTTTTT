package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	common "go-admin/common/models"
)

// 「折扣」按钮位（1804900000000）与「同步异常」页（1805900000000）曾共用
// 菜单 id 9542：menu_id 是主键、种子走 upsert，后跑的迁移把先跑的那一行
// 整个改写成自己的页——供应商管理页的「折扣」按钮就此消失。两个迁移按版本
// 先后跑在同一张表上：各自的菜单行都在，授权各归各。
func TestAnomalyPageAndRatesButtonKeepTheirOwnMenus(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	for _, m := range []any{&adminmodels.SysRole{}, &adminmodels.SysMenu{}, &adminmodels.SysApi{}, &common.Migration{}} {
		if err := db.AutoMigrate(m); err != nil {
			t.Fatalf("migrate %T: %v", m, err)
		}
	}
	if err := db.Create(&adminmodels.SysRole{RoleName: "系统管理员", RoleKey: "admin", RoleSort: 1}).Error; err != nil {
		t.Fatalf("seed the admin role: %v", err)
	}
	// 版本顺序：折扣直调在前，同步异常在后。
	for _, step := range []struct {
		version string
		run     func(*gorm.DB, string) error
	}{
		{"1804900000000", _1804900000000NasubRateApplyAdminRate},
		{"1805900000000", _1805900000000NasubChannelAnomaly},
	} {
		if err := step.run(db, step.version); err != nil {
			t.Fatalf("migrate %s: %v", step.version, err)
		}
	}

	menu := func(id int) adminmodels.SysMenu {
		t.Helper()
		var got adminmodels.SysMenu
		if err := db.Where("menu_id = ?", id).First(&got).Error; err != nil {
			t.Fatalf("read menu %d: %v", id, err)
		}
		return got
	}
	// 「折扣」按钮位还在，还是按钮位。
	if got := menu(nasubUsersRatesMenu); got.MenuName != "NaSubUsersRates" || got.MenuType != "F" || got.ParentId != nasubUsersMenu {
		t.Fatalf("menu %d = %q (%s, parent %d), want the supplier page's rates button", nasubUsersRatesMenu, got.MenuName, got.MenuType, got.ParentId)
	}
	// 「同步异常」页有自己的行，两个 id 不是同一个。
	if got := menu(nasubAnomaliesMenu); got.MenuName != "NaSubAdminAnomalies" || got.MenuType != "C" || got.ParentId != nasubAdminDirId {
		t.Fatalf("menu %d = %q (%s, parent %d), want the anomaly page", nasubAnomaliesMenu, got.MenuName, got.MenuType, got.ParentId)
	}
	if nasubAnomaliesMenu == nasubUsersRatesMenu {
		t.Fatal("the anomaly page and the rates button share a menu id")
	}
	// 页面授给了 admin 角色；按钮位按设计不授角色模板。
	var granted []int64
	if err := db.Raw("SELECT menu_id FROM sys_role_menu WHERE menu_id IN (?, ?)", nasubUsersRatesMenu, nasubAnomaliesMenu).Scan(&granted).Error; err != nil {
		t.Fatalf("read the grants: %v", err)
	}
	if len(granted) != 1 || granted[0] != nasubAnomaliesMenu {
		t.Fatalf("grants among the two menus = %v, want only the anomaly page", granted)
	}
}
