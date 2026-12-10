package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

func menuCollisionDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&adminmodels.SysMenu{}, &adminmodels.SysRole{}, &adminmodels.SysApi{}, &common.Migration{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE casbin_rule (id INTEGER PRIMARY KEY AUTOINCREMENT, ptype TEXT, v0 TEXT, v1 TEXT, v2 TEXT, v3 TEXT, v4 TEXT, v5 TEXT)").Error; err != nil {
		t.Fatal(err)
	}
	for _, role := range []adminmodels.SysRole{
		{RoleId: 1, RoleKey: "admin", RoleName: "admin"},
		{RoleId: 8, RoleKey: models.RoleKeyPortal, RoleName: "supplier"},
		{RoleId: 9, RoleKey: models.RoleKeyPortalSub, RoleName: "sub"},
		{RoleId: 10, RoleKey: "channel-operator", RoleName: "operator"},
		{RoleId: 11, RoleKey: "custom-portal", RoleName: "custom portal"},
	} {
		if err := db.Create(&role).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, menu := range []adminmodels.SysMenu{
		{MenuId: nasubAdminOpsDir, MenuName: "NaSubAdminOpsDir", Title: "配置与运维", MenuType: "M", Paths: "/0/9547"},
		{MenuId: nasubChannelDir, MenuName: "NaSubChannelDir", Title: "渠道", MenuType: "M", Paths: "/0/9584"},
	} {
		if err := db.Create(&menu).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := _1837000000000NasubAdminChannels(db, "1837000000000"); err != nil {
		t.Fatal(err)
	}
	if err := _1848000000000NasubPortalSettlements(db, "1848000000000"); err != nil {
		t.Fatal(err)
	}
	if err := _1872000000000NasubPortalSettlementsSupplierOnly(db, "1872000000000"); err != nil {
		t.Fatal(err)
	}
	for _, grant := range [][2]int{{10, nasubAdminChannelsMenu}, {10, nasubPortalSettlementsMenu}, {11, nasubPortalSettlementsMenu}} {
		if err := db.Exec("INSERT INTO sys_role_menu (role_id, menu_id) VALUES (?, ?)", grant[0], grant[1]).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestNasubMenuCollisionRepairPreservesSupplierAndBackendGrants(t *testing.T) {
	for _, oldButton := range []bool{false, true} {
		t.Run(map[bool]string{false: "overwritten-page", true: "partial-upgrade"}[oldButton], func(t *testing.T) {
			db := menuCollisionDB(t)
			if oldButton {
				if err := db.Model(&adminmodels.SysMenu{}).Where("menu_id = ?", nasubPortalSettlementsMenu).
					Updates(map[string]interface{}{"menu_name": "NaSubAdminChannelsTest", "menu_type": "F", "parent_id": nasubAdminChannelsMenu}).Error; err != nil {
					t.Fatal(err)
				}
			}
			for run := 0; run < 2; run++ {
				if err := _1877000000000NasubMenuCollisionRepair(db, "1877000000000"); err != nil {
					t.Fatal(err)
				}
				var button, page adminmodels.SysMenu
				if err := db.First(&button, "menu_id = ?", nasubAdminChannelsTestRepairedMenu).Error; err != nil {
					t.Fatal(err)
				}
				if err := db.First(&page, "menu_id = ?", nasubPortalSettlementsMenu).Error; err != nil {
					t.Fatal(err)
				}
				if button.MenuName != "NaSubAdminChannelsTest" || button.Permission != "nasub:adminchannels:test" || button.ParentId != nasubAdminChannelsMenu || button.MenuType != "F" {
					t.Fatalf("wrong test button: %+v", button)
				}
				if page.MenuName != "NaSubPortalSettlements" || page.Permission != "" || page.ParentId != nasubChannelDir || page.MenuType != "C" || page.Component != "/nasub/portal/settlements/index" {
					t.Fatalf("supplier page still contains button attributes: %+v", page)
				}
				for _, want := range []struct {
					role, menu int
					count      int64
				}{
					{1, button.MenuId, 1}, {10, button.MenuId, 1}, {8, button.MenuId, 0}, {9, button.MenuId, 0},
					{1, page.MenuId, 0}, {10, page.MenuId, 0}, {8, page.MenuId, 1}, {9, page.MenuId, 0}, {11, page.MenuId, 1},
				} {
					var n int64
					if err := db.Table("sys_role_menu").Where("role_id = ? AND menu_id = ?", want.role, want.menu).Count(&n).Error; err != nil {
						t.Fatal(err)
					}
					if n != want.count {
						t.Fatalf("role %d menu %d: grants=%d want=%d", want.role, want.menu, n, want.count)
					}
				}
				var policies int64
				if err := db.Table("casbin_rule").Where("v0 = ?", models.RoleKeyPortal).Count(&policies).Error; err != nil {
					t.Fatal(err)
				}
				if policies != 2 {
					t.Fatalf("supplier API policies changed: %d", policies)
				}
				if err := db.Where("version = ?", "1877000000000").Delete(&common.Migration{}).Error; err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestNasubMenuCollisionRepairRefusesUnrelatedMenuOwner(t *testing.T) {
	db := menuCollisionDB(t)
	if err := db.Create(&adminmodels.SysMenu{MenuId: nasubAdminChannelsTestRepairedMenu, MenuName: "CustomerMenu", Title: "custom", MenuType: "C"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := _1877000000000NasubMenuCollisionRepair(db, "1877000000000"); err == nil {
		t.Fatal("unrelated menu was overwritten")
	}
	var custom adminmodels.SysMenu
	if err := db.First(&custom, "menu_id = ?", nasubAdminChannelsTestRepairedMenu).Error; err != nil {
		t.Fatal(err)
	}
	if custom.MenuName != "CustomerMenu" {
		t.Fatalf("custom menu changed: %+v", custom)
	}
	var versions int64
	if err := db.Model(&common.Migration{}).Where("version = ?", "1877000000000").Count(&versions).Error; err != nil {
		t.Fatal(err)
	}
	if versions != 0 {
		t.Fatal("failed repair was marked complete")
	}
}
