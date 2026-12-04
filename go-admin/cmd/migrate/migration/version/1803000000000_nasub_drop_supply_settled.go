package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 主表的已结（美元）落库列（settled_usd）下线：已用/已结/待结（美元）
// 三列都不再保存到数据库，读侧全部现算——已用 = 子表渠道消耗快照合计 ×
// 主站点换算，已结 = 已结算日账单面额合计（经渠道回链到批次，channels
// 包 supplySettled），待结 = 已用 − 已结。老库删列、新链补建后删
//（HasColumn 守卫；模型已无该字段，AutoMigrate 不再建它）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1803000000000NasubDropSupplySettled)
}

func _1803000000000NasubDropSupplySettled(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.Supply{}); err != nil {
			return err
		}
		if tx.Migrator().HasColumn(&models.Supply{}, "settled_usd") {
			if err := tx.Migrator().DropColumn(&models.Supply{}, "settled_usd"); err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
