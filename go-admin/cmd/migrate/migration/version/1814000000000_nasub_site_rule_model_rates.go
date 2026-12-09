package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 推送规则的逐模型折扣上线：nasub_site_push_rule 补 model_rates 列
// （JSON {"模型名": 折扣}，空 = 全按行折扣 0~2，0.1 = 一折）。纯列变更，
// 无 sys_api / 菜单变更——端点不变，PUT 载荷扩展。AutoMigrate 幂等。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1814000000000NasubSiteRuleModelRates)
}

func _1814000000000NasubSiteRuleModelRates(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.SitePushRule{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
