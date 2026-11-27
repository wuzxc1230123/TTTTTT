package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 工作台「添加供货」独立页（portal-ux-refactor P1-1 的落地）：上号从
// 「我的渠道」的工具栏弹窗升级为专属页面（/portal/upload）。菜单 C 9610 +
// 按钮位 F 9611（权限串与 9608/9511 相同，nasub:channels:add——接口与
// casbin 白名单早已就绪，这里只补菜单与角色授权）。9608 保留：同一权限
// 串两处并存无害，旧页面在管理台入口迁移前仍要用它。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1798100000000NasubPortalUploadMenu)
}

func _1798100000000NasubPortalUploadMenu(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		page := adminmodels.SysMenu{MenuId: 9610, MenuName: "NaSubPortalUpload", Title: "添加供货",
			Icon: "upload", Path: "/portal/upload", Component: "/nasub/portal/upload/index",
			Sort: 0, Visible: "0", IsFrame: "1"}
		page.ParentId, page.MenuType, page.Paths = 9600, "C", "/0/9600/9610"
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}
		button := adminmodels.SysMenu{MenuId: 9611, MenuName: "NaSubPortalUploadAdd", Title: "提交供货",
			MenuType: "F", ParentId: 9610, Permission: "nasub:channels:add", Sort: 1,
			Visible: "0", IsFrame: "1", Paths: "/0/9600/9610/9611"}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", button.MenuId, &button); err != nil {
			return err
		}
		var role adminmodels.SysRole
		if err := tx.Where("role_key = ?", roleNasubPortal).First(&role).Error; err == nil {
			for _, menuId := range []int{9610, 9611} {
				if err := tx.Exec(
					"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
					role.RoleId, menuId, role.RoleId, menuId).Error; err != nil {
					return err
				}
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
