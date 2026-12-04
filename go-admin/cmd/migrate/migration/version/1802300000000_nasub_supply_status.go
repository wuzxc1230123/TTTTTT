package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 上传主表的批次意向状态列（status，1 启用 / 2 停用，默认 1）：主表先改、
// 子表渠道随后级联收敛（SetSupplyStatus / CommitSupplyStatus 的意图先行）。
// 旧行经 ADD COLUMN 的 DEFAULT 补 1，无需回填。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1802300000000NasubSupplyStatus)
}

func _1802300000000NasubSupplyStatus(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.Supply{}); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
