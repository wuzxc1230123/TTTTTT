package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 下线「实时账单」页面：后台菜单 9530（/nasub/admin/request-logs）、工作台
// 菜单 9612（/portal/request-logs）与接口登记 /nasub/channels/:id/logs
// （id 9566）一并清理；casbin 按路径删，覆盖子供应商角色复制出的策略行，
// sys_role_menu 按 menu_id 删，覆盖所有复制过该菜单的角色。建这些行的
// 1798200000000 号种子已删除，这里兜底已跑过旧迁移的库。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1800800000000NasubDropRequestLogs)
}

func _1800800000000NasubDropRequestLogs(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		path := "/api/v1/nasub/channels/:id/logs"
		// 先删 sys_menu_api_rule 子行，否则 FK（sys_api_id / sys_menu_menu_id）
		// 会阻止下面 sys_api、sys_menu 的删除
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_menu_menu_id IN (9530, 9612)"+
			" OR sys_api_id IN (SELECT id FROM sys_api WHERE path = ?)", path)
		tx.Exec("DELETE FROM sys_api WHERE path = ?", path)
		tx.Exec("DELETE FROM casbin_rule WHERE v1 = ?", path)
		tx.Exec("DELETE FROM sys_role_menu WHERE menu_id IN (9530, 9612)")
		tx.Exec("DELETE FROM sys_menu WHERE menu_id IN (9530, 9612)")
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
