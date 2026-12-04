package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 回填旧结账记录的换算口径（面额/汇率两列上线前的历史行）：
//   - face_usd：账单口径取其结清账单（nasub_settle_bill）的面额合计，
//     更早的冻结明细口径取 settlement_item 的面额合计；
//   - exchange_rate：历史行未记汇率，按当前默认约定 6.7 冻结补齐。
// 只补 face_usd = 0 的普通行（冲销行两值恒空；已按新口径登记的行不动），
// 幂等可重跑。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1800500000000NasubSettlementBackfill)
}

func _1800500000000NasubSettlementBackfill(db *gorm.DB, version string) error {
	// 列由 AutoMigrate 加出、可空：历史行的现值是 NULL 而非 0，两个值都要兜。
	if err := db.Exec(`UPDATE nasub_settlement s SET s.face_usd = COALESCE((
		SELECT SUM(b.face_usd) FROM nasub_settle_bill b WHERE b.settlement_id = s.id), (
		SELECT SUM(i.face_usd) FROM nasub_settlement_item i WHERE i.settlement_id = s.id))
		WHERE (s.face_usd IS NULL OR s.face_usd = 0) AND s.reverses_id = 0`).Error; err != nil {
		return err
	}
	if err := db.Exec(`UPDATE nasub_settlement SET exchange_rate = 6.7
		WHERE (exchange_rate IS NULL OR exchange_rate = 0) AND reverses_id = 0
		AND face_usd IS NOT NULL AND face_usd > 0`).Error; err != nil {
		return err
	}
	return db.Create(&common.Migration{Version: version}).Error
}
