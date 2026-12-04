package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// legacyChannelSettleRate 快照该迁移当时的列定义：后续迁移
// 1800000000000 已从运行时 models.Channel 删除 SettleRate 并 DropColumn，
// 直接用运行期模型做 AddColumn 会导致全新空库找不到字段而卡死。
type legacyChannelSettleRate struct {
	SettleRate *float64 `gorm:"type:decimal(18,6)"`
}

func (legacyChannelSettleRate) TableName() string { return "nasub_channel" }

// 渠道级结算折扣覆盖（每人每渠道各自定价）：nasub_channel 加 settle_rate
// decimal(18,6) NULL。NULL = 随模板；定价查找为 渠道覆盖 > 模板 > 1。
// 对账单与签字照旧冻结当时的折扣，改价只影响下一张账。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1795251000000NasubChannelSettleRate)
}

func _1795251000000NasubChannelSettleRate(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if !tx.Migrator().HasColumn(&legacyChannelSettleRate{}, "settle_rate") {
			if err := tx.Migrator().AddColumn(&legacyChannelSettleRate{}, "SettleRate"); err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
