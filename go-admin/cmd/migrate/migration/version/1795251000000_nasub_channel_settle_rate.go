package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 渠道级结算折扣覆盖（每人每渠道各自定价）：nasub_channel 加 settle_rate
// decimal(18,6) NULL。NULL = 随模板；定价查找为 渠道覆盖 > 模板 > 1。
// 对账单与签字照旧冻结当时的折扣，改价只影响下一张账。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1795251000000NasubChannelSettleRate)
}

func _1795251000000NasubChannelSettleRate(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if !tx.Migrator().HasColumn(&models.Channel{}, "settle_rate") {
			if err := tx.Migrator().AddColumn(&models.Channel{}, "SettleRate"); err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
