package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 下线「操作记录」页面（/portal/audit-logs）：删除菜单 9607、角色授权与
// 该页的接口授权。后端审计数据与写入路径保留，仅不再提供供应商侧界面。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549117NasubDropAuditLogs)
}

func _1794997549117NasubDropAuditLogs(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM sys_role_menu WHERE menu_id = 9607").Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM sys_menu WHERE menu_id = 9607").Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM casbin_rule WHERE v1 = '/api/v1/nasub/auditlogs'").Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
