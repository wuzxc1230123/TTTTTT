package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 可选模型清单下线删除、改为启停（「渠道分组」页同款交互）：nasub_type_models
// 增补 Disabled 列（逗号分隔的停用模型，⊂ Models），存量行停用集为空 =
// 全部启用，清单内容不变。表与 Models 列由 1797400000000 建立。
//
// 幂等：AutoMigrate 只补缺列。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1802100000000NasubTypeModelsDisabled)
}

func _1802100000000NasubTypeModelsDisabled(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.TypeModels{}); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
