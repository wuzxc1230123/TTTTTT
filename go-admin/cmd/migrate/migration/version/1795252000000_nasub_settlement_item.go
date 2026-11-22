package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 结账渠道明细（结账重构）：nasub_settlement_item 建表。一次结账冻结每个
// 被结渠道的 面额/折扣/应付/窗口 —— 每一笔支付都能回溯到它覆盖了哪些渠道。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1795252000000NasubSettlementItem)
}

func _1795252000000NasubSettlementItem(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.SettlementItem{}); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
