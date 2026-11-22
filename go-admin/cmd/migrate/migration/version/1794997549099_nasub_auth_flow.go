package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// nasub_auth_flow：敏感操作 proof（P1 密码版）的短命状态表；登录两步验证
// 的流（P2）复用同一张表（设计文档 §4.2 auth_flow 行）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549099NasubAuthFlow)
}

func _1794997549099NasubAuthFlow(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.AuthFlow{}); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
