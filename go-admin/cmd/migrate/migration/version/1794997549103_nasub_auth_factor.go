package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// nasub_auth_factor：两步验证因子表（设计 §4.2 auth_factor 行，P2 语义，
// 随 nasub-import 一起落地：导入旧系统因子需要它存在）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549103NasubAuthFactor)
}

func _1794997549103NasubAuthFactor(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.AuthFactor{}); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
