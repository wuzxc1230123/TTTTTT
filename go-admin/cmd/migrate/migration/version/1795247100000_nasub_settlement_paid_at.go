package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 结算期间（结算分析 P2③）：nasub_settlement 加 paid_at datetime(3) 可空列。
// 录入时可补记历史期间（跨月补录不再把期间报表打歪）；nil = 录入即期间，
// 期间过滤一律读 COALESCE(paid_at, created_at)。表当前为空（增量口径切换时
// 核实过），无回填必要；列存在性检查让重复执行安全。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1795247100000NasubSettlementPaidAt)
}

func _1795247100000NasubSettlementPaidAt(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if !tx.Migrator().HasColumn(&models.Settlement{}, "paid_at") {
			if err := tx.Migrator().AddColumn(&models.Settlement{}, "PaidAt"); err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
