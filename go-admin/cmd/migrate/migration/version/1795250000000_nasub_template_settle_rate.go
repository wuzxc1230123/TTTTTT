package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 模板结算折扣（渠道差价/一次性结算）：nasub_template 加 settle_rate
// decimal(18,6) NOT NULL DEFAULT 1。应付 = 面额消耗 × 折扣；面额（日志口径）
// 永不改写，对账单与签字冻结当时折扣——改折扣只影响下一张账，不重写历史。
// 默认 1 = 面额，旧行为不变。列存在性检查让重复执行安全。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1795250000000NasubTemplateSettleRate)
}

func _1795250000000NasubTemplateSettleRate(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if !tx.Migrator().HasColumn(&models.Template{}, "settle_rate") {
			if err := tx.Migrator().AddColumn(&models.Template{}, "SettleRate"); err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
