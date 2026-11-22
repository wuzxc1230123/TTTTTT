package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 后台侧「操作审计」菜单（9521）改指后台薄包装：它与工作台菜单（9607）共
// 享 AuditLogsPanel，但 keep-alive 要求组件名等于各自 menu_name，共用一个
// 文件会让两侧缓存互串（checksilent menu-name-mismatch 的告警即此）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549106NasubAuditMenuFix)
}

func _1794997549106NasubAuditMenuFix(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("UPDATE sys_menu SET component = '/nasub/admin/audit-logs/index' WHERE menu_id = ? AND component = ?",
			9521, "/nasub/audit-logs/index").Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
