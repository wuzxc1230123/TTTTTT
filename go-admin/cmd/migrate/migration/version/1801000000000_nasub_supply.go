package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 上传主表 nasub_supply + 渠道子记录回链：上号不再选模板，改为按请求模型
// 与启用模板求交集，每个交集非空的模板落一条 nasub_channel（supply_id 指回
// 本次提交的主表行）。旧渠道行 supply_id 为 NULL（AddSupplyDialog 老路径）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1801000000000NasubSupply)
}

func _1801000000000NasubSupply(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.Supply{}, &models.Channel{}); err != nil {
			return err
		}
		// 完成行不写会让这张表每次启动都被当作未应用重跑一遍（幂等无害，
		// 但日志与 apply 计数会一直说谎）
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
