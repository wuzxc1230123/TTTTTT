package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 渠道账单核对表：渠道转禁用后其最后一段消耗要等站点账本落定（中继批量
// 刷盘 + 管理读 ~60s 缓存），核对循环每两分钟读一次 log-stat
// 直到读数稳定或 20 分钟窗口用尽——禁用渠道的最终金额由此在结算
// 口径上一致，而不是等到每日全量对账。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1799800000000NasubBillCheck)
}

func _1799800000000NasubBillCheck(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.BillCheck{}); err != nil {
			return err
		}
		// 完成行不写会让这张表每次启动都被当作未应用重跑一遍（幂等无害，
		// 但日志与 apply 计数会一直说谎）
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
