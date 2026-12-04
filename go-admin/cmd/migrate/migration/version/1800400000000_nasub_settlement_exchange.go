package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 结账记录冻结换算口径：nasub_settlement 增加 face_usd（本笔结清账单的面额
// 合计）与 exchange_rate（登记时采用的美元兑人民币汇率，前端默认 6.7）——
// 支付金额 = 面额×折扣之和 ÷ 汇率，两个新列让每笔支付能还原当时的换算。
// AutoMigrate 幂等加列，旧行两值为 0（无换算口径）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1800400000000NasubSettlementExchange)
}

func _1800400000000NasubSettlementExchange(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.Settlement{}); err != nil {
		return err
	}
	return db.Create(&common.Migration{Version: version}).Error
}
