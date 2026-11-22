package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 工作台「我的渠道」页开放上号：接口与 casbin 在 §4.9 种子里早已放进工作台
// 白名单（POST /nasub/channels），服务端 Create 对供应商本就按 caller 归属，
// 缺的只是按钮权限——挂「我的渠道」(9601) 下的 F 菜单，权限串与后台 9511
// 相同（nasub:channels:add），只授供应商角色（后台两角色已有 9511）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549120NasubPortalChannelAdd)
}

func _1794997549120NasubPortalChannelAdd(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		menu := adminmodels.SysMenu{MenuId: 9608, MenuName: "NaSubPortalChannelsAdd", Title: "上号",
			MenuType: "F", ParentId: 9601, Permission: "nasub:channels:add", Sort: 1,
			Visible: "0", IsFrame: "1", Paths: "/0/9600/9601/9608"}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", menu.MenuId, &menu); err != nil {
			return err
		}
		var role adminmodels.SysRole
		if err := tx.Where("role_key = ?", roleNasubPortal).First(&role).Error; err == nil {
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				role.RoleId, menu.MenuId, role.RoleId, menu.MenuId).Error; err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
