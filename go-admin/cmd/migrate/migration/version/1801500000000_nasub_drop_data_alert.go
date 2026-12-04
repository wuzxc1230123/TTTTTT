package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 下线「数据预警」：后台菜单 9526（/nasub/alerts）、接口登记
// /api/v1/nasub/alerts（id 9561）与表 nasub_data_alert 一并清理。建这些行
// 的 1796200000000 号种子已删除，这里兜底已跑过旧迁移的库。casbin 按
// 路径删，sys_role_menu 按 menu_id 删，覆盖所有复制过该菜单/策略的角色。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1801500000000NasubDropDataAlert)
}

func _1801500000000NasubDropDataAlert(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DROP TABLE IF EXISTS nasub_data_alert").Error; err != nil {
			return err
		}
		// 先删 sys_menu_api_rule 子行，否则 FK（sys_api_id / sys_menu_menu_id）
		// 会阻止下面 sys_api、sys_menu 的删除
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_menu_menu_id = 9526" +
			" OR sys_api_id IN (SELECT id FROM sys_api WHERE path = '/api/v1/nasub/alerts')")
		tx.Exec("DELETE FROM sys_api WHERE path = '/api/v1/nasub/alerts'")
		tx.Exec("DELETE FROM casbin_rule WHERE v1 = '/api/v1/nasub/alerts'")
		tx.Exec("DELETE FROM sys_role_menu WHERE menu_id = 9526")
		tx.Exec("DELETE FROM sys_menu WHERE menu_id = 9526")
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
