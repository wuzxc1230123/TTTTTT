package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 结算对账读数表上线（nasub_settlement_reconcile）：结算轮对重算窗内的
// 日子，把本地按渠道聚合的原始 quota 与站点 /api/log/stat 的同窗合计逐
// 渠道比对，(站点, 账单日) 一行读数——ok / diff（两边不一致，落痕不改
// 账）/ error（站点问不到，非差异）/ deferred（日志未收全整日让路）。
// 结算清单行按天聚合展示（差 > 错 > 让路 > 一致），无新端点无按钮——
// 纯读数面，数据由 worker 自动落。
//
// 幂等：AutoMigrate。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1853000000000NasubSettlementReconcile)
}

func _1853000000000NasubSettlementReconcile(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.SettlementReconcile{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
