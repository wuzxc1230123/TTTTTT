package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 上传主表补 model_mapping 列（RPM/代理/模型映射显式落在 nasub_supply 主
// 表，模型映射原随 extra JSON，补独立列便于查询）。本号原还种了「代理池」
// （nasub_proxy_pool 表、后台菜单 9536/9537、接口 +50~+53），功能下线后
// 迁出——已跑过旧种子的库由 1801400000000 号清理。幂等：AutoMigrate，
// 可重复执行。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1801100000000NasubSupplyModelMapping)
}

func _1801100000000NasubSupplyModelMapping(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.Supply{}); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
