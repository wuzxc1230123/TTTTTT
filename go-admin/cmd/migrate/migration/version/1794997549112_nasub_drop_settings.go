package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 拆除系统设置模块（settings 族）：删 nasub_setting / nasub_brand 表、
// settings 路由的 sys_api/casbin/菜单关联。107 号迁移种的菜单（9526/9527）
// 一并清理；107 文件本身已删除，这里兜底已跑过旧迁移的库。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549112NasubDropSettings)
}

func _1794997549112NasubDropSettings(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 表
		tx.Exec("DROP TABLE IF EXISTS nasub_setting")
		tx.Exec("DROP TABLE IF EXISTS nasub_brand")
		// 路由种子 + casbin
		settingPaths := []string{
			"/api/v1/nasub/settings",
			"/api/v1/nasub/settings/logo",
		}
		// 先删 sys_menu_api_rule 子行，否则 FK（sys_api_id / sys_menu_menu_id）
		// 会阻止下面 sys_api、sys_menu 的删除
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_menu_menu_id IN (9526, 9527)"+
			" OR sys_api_id IN (SELECT id FROM sys_api WHERE path IN (?, ?))",
			settingPaths[0], settingPaths[1])
		for _, path := range settingPaths {
			tx.Exec("DELETE FROM sys_api WHERE path = ?", path)
			tx.Exec("DELETE FROM casbin_rule WHERE v1 = ?", path)
		}
		// 菜单（系统设置页与其「修改」按钮）+ 角色关联
		tx.Exec("DELETE FROM sys_menu WHERE menu_id IN (9526, 9527)")
		tx.Exec("DELETE FROM sys_role_menu WHERE menu_id IN (9526, 9527)")
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_api_id NOT IN (SELECT id FROM sys_api)")
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
