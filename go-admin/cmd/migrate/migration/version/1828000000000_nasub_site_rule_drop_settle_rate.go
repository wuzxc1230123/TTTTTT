package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 行折扣退场：折扣只留逐模型一档（modelRates），没配置的模型按面值 1 结
// 算。nasub_site_push_rule 的 settle_rate 列删除，列里的旧行折扣一并退役
// ——折扣的取值口径从此只有 EffectiveRate 一处（逐模型命中即用、没配置按
// 面值）。新库按当前模型 AutoMigrate 本就没有该列，删列前先探列在。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1828000000000NasubSiteRuleDropSettleRate)
}

func _1828000000000NasubSiteRuleDropSettleRate(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.SitePushRule{}); err != nil {
		return err
	}
	if db.Migrator().HasColumn(&models.SitePushRule{}, "settle_rate") {
		if err := db.Migrator().DropColumn(&models.SitePushRule{}, "settle_rate"); err != nil {
			return err
		}
	}
	return db.Transaction(func(tx *gorm.DB) error {
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
