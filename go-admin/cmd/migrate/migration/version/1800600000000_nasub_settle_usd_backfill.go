package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 结算口径重定义的历史数据修复：
//   - 面额（settle_usd）= Σ(账单面额 × 账单冻结折扣)，即结算金额合计；
//     旧冻结明细口径同理（item 面额 × item 折扣）。
//   - 支付金额（amount_usd）重写为 面额 ÷ 汇率（两位小数）——此前历史行
//     的 amount 是面额×折扣之和本身，未除汇率。
//   - 消耗（face_usd 列）上一迁移已回填原始面额之和，不动。
//
// 只处理普通行（冲销行金额/口径恒空），幂等可重跑。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1800600000000NasubSettleUsdBackfill)
}

func _1800600000000NasubSettleUsdBackfill(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.Settlement{}); err != nil {
		return err
	}
	if err := db.Exec(`UPDATE nasub_settlement s SET s.settle_usd = COALESCE((
		SELECT SUM(b.face_usd * b.rate) FROM nasub_settle_bill b WHERE b.settlement_id = s.id), (
		SELECT SUM(i.face_usd * i.rate) FROM nasub_settlement_item i WHERE i.settlement_id = s.id))
		WHERE (s.settle_usd IS NULL OR s.settle_usd = 0) AND s.reverses_id = 0`).Error; err != nil {
		return err
	}
	if err := db.Exec(`UPDATE nasub_settlement
		SET amount_usd = ROUND(settle_usd / exchange_rate, 2)
		WHERE settle_usd IS NOT NULL AND settle_usd > 0
		  AND exchange_rate IS NOT NULL AND exchange_rate > 0
		  AND reverses_id = 0`).Error; err != nil {
		return err
	}
	return db.Create(&common.Migration{Version: version}).Error
}
