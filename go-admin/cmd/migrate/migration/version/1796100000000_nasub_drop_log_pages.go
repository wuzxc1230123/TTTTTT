package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 下线「使用日志」页面：后台菜单 9519（/nasub/admin/logs）、工作台菜单
// 9602（/portal/logs）与 9603（nasub:logs:scopeAll 按钮），接口登记
// /nasub/logs、/nasub/logs/groups、/nasub/logs/export 与对应 casbin 一并
// 清理。100/9101/9102 号种子已同步回改，这里兜底已跑过旧迁移的库。
// 同步链路与结算明细的 ChannelUsage 不动：结账时段用量仍走日志库。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1796100000000NasubDropLogPages)
}

func _1796100000000NasubDropLogPages(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		paths := []string{
			"/api/v1/nasub/logs",
			"/api/v1/nasub/logs/groups",
			"/api/v1/nasub/logs/export",
		}
		// 先删 sys_menu_api_rule 子行，否则 FK（sys_api_id / sys_menu_menu_id）
		// 会阻止下面 sys_api、sys_menu 的删除
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_menu_menu_id IN (9519, 9602, 9603)"+
			" OR sys_api_id IN (SELECT id FROM sys_api WHERE path IN (?, ?, ?))",
			paths[0], paths[1], paths[2])
		for _, path := range paths {
			tx.Exec("DELETE FROM sys_api WHERE path = ?", path)
			tx.Exec("DELETE FROM casbin_rule WHERE v1 = ?", path)
		}
		tx.Exec("DELETE FROM sys_role_menu WHERE menu_id IN (9519, 9602, 9603)")
		tx.Exec("DELETE FROM sys_menu WHERE menu_id IN (9519, 9602, 9603)")
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
