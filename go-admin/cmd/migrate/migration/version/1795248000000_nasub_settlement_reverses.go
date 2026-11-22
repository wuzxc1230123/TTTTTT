package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 冲销（结算分析 P2⑤）：nasub_settlement 加 reverses_id int 列（0 = 普通结账）。
// 冲销行金额为负、指向被冲销的原行，已结合计仍读 SUM——冲销自动净额化；
// 不修改不删除，append-only 的审计性质不变。列存在性检查让重复执行安全。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1795248000000NasubSettlementReverses)
}

func _1795248000000NasubSettlementReverses(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if !tx.Migrator().HasColumn(&models.Settlement{}, "reverses_id") {
			if err := tx.Migrator().AddColumn(&models.Settlement{}, "ReversesId"); err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
