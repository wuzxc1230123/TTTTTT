package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 后台目录的「使用日志」菜单已随使用日志功能下线，不再创建（存量库由
// 兜底迁移清理）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549102NasubAdminReadMenus)
}

func _1794997549102NasubAdminReadMenus(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
