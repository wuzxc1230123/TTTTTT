package version

import (
	"fmt"
	"runtime"
	"strconv"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 1837 and 1848 both assigned menu 9594. Keep the supplier page at its
// established ID and restore the overwritten channel-test button at a new ID.
// Historical migrations remain unchanged so existing installs receive a repair.
const nasubAdminChannelsTestRepairedMenu = 9675

func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1877000000000NasubMenuCollisionRepair)
}

func _1877000000000NasubMenuCollisionRepair(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var channelPage, portalDir adminmodels.SysMenu
		if err := tx.Where("menu_id = ?", nasubAdminChannelsMenu).First(&channelPage).Error; err != nil {
			return err
		}
		if err := tx.Where("menu_id = ?", nasubChannelDir).First(&portalDir).Error; err != nil {
			return err
		}
		button := adminmodels.SysMenu{
			MenuId: nasubAdminChannelsTestRepairedMenu, MenuName: "NaSubAdminChannelsTest", Title: "渠道测试",
			MenuType: "F", ParentId: nasubAdminChannelsMenu, Permission: "nasub:adminchannels:test",
			Paths: channelPage.Paths + "/" + strconv.Itoa(nasubAdminChannelsTestRepairedMenu),
			Sort:  1, Visible: "0", IsFrame: "1",
		}
		page := adminmodels.SysMenu{
			MenuId: nasubPortalSettlementsMenu, MenuName: "NaSubPortalSettlements", Title: "结算记录",
			Icon: "money", Path: "/nasub/portal/settlements", MenuType: "C", ParentId: nasubChannelDir,
			Paths:     portalDir.Paths + "/" + strconv.Itoa(nasubPortalSettlementsMenu),
			Component: "/nasub/portal/settlements/index", Sort: 4, Visible: "0", IsFrame: "1",
		}
		for _, menu := range []adminmodels.SysMenu{button, page} {
			var existing adminmodels.SysMenu
			err := tx.Unscoped().Where("menu_id = ?", menu.MenuId).Take(&existing).Error
			if err != nil && err != gorm.ErrRecordNotFound {
				return err
			}
			if err == nil && existing.MenuName != menu.MenuName && !(menu.MenuId == nasubPortalSettlementsMenu && existing.MenuName == "NaSubAdminChannelsTest") {
				return fmt.Errorf("menu %d is owned by %q; refusing to overwrite it", menu.MenuId, existing.MenuName)
			}
			// Struct Updates omits empty strings: it would leave the old test
			// permission on the supplier page. Write those zero values explicitly.
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "menu_id"}},
				DoUpdates: clause.AssignmentColumns([]string{"menu_name", "title", "icon", "path", "paths", "menu_type", "action", "permission", "parent_id", "component", "sort", "visible", "is_frame", "deleted_at", "updated_at"}),
			}).Create(&menu).Error; err != nil {
				return err
			}
		}

		// The collided row also inherited backend role grants. Move only roles
		// that own the channel page (plus admin); retain unrelated custom grants.
		var backendRoles []int
		if err := tx.Model(&adminmodels.SysRole{}).
			Where("role_key NOT IN ?", []string{models.RoleKeyPortal, models.RoleKeyPortalSub, models.RoleKeyPortalMaster}).
			Where("role_key = ? OR (role_id IN (SELECT role_id FROM sys_role_menu WHERE menu_id = ?) AND role_id IN (SELECT role_id FROM sys_role_menu WHERE menu_id = ?))", "admin", nasubAdminChannelsMenu, nasubPortalSettlementsMenu).
			Pluck("role_id", &backendRoles).Error; err != nil {
			return err
		}
		for _, roleID := range backendRoles {
			if err := tx.Exec("INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				roleID, button.MenuId, roleID, button.MenuId).Error; err != nil {
				return err
			}
		}
		if len(backendRoles) > 0 {
			if err := tx.Exec("DELETE FROM sys_role_menu WHERE menu_id = ? AND role_id IN ?", page.MenuId, backendRoles).Error; err != nil {
				return err
			}
		}
		// Preserve the supplier-only policy introduced by 1872, including when
		// repairing a partially upgraded database.
		if err := tx.Exec("DELETE FROM sys_role_menu WHERE menu_id IN ? AND role_id IN (SELECT role_id FROM sys_role WHERE role_key = ?)",
			[]int{page.MenuId, button.MenuId}, models.RoleKeyPortalSub).Error; err != nil {
			return err
		}
		var suppliers []int
		if err := tx.Model(&adminmodels.SysRole{}).Where("role_key = ?", models.RoleKeyPortal).Pluck("role_id", &suppliers).Error; err != nil {
			return err
		}
		for _, roleID := range suppliers {
			if err := tx.Exec("INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				roleID, page.MenuId, roleID, page.MenuId).Error; err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
