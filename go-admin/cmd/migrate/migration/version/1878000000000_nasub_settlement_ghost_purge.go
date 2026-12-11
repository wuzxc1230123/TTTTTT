package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 幽灵行清场（2026-12-11 全量审计 P0 收口）：pruneSubBills 曾用软删清
// 「归并子账号的旧口径未结账单」——同事务里明细是 Unscoped 硬删、账单却
// 是软删，两处不一致埋了三个坑：① 全库结算清单/合计与供应商面分页行都
// 是 Table() 裸查询（不走 gorm 软删过滤），幽灵账单照常进清单与合计（多
// 算）；② 幽灵行占着 (供应商, 账单日) 唯一索引位，归并链恢复后缺单补账
// 撞键；③ 对账读数的清场也是软删、upsert 命中 DO UPDATE 不复活，读数静
// 默丢失。代码侧已全部改 Unscoped 硬删并给裸查询补 deleted_at = 0；本迁
// 移把库里的存量幽灵行一次删净。幂等：按 deleted_at <> 0 选行，删完即空
// 集，重放无害。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1878000000000NasubSettlementGhostPurge)
}

func _1878000000000NasubSettlementGhostPurge(db *gorm.DB, version string) error {
	// 先删幽灵账单的明细（账单将删，子行不留孤儿）
	if err := db.Exec(
		"DELETE FROM nasub_settlement_bill_item WHERE bill_id IN (SELECT id FROM nasub_settlement_bill WHERE deleted_at <> 0)",
	).Error; err != nil {
		return err
	}
	if err := db.Exec(
		"DELETE FROM nasub_settlement_bill WHERE deleted_at <> 0",
	).Error; err != nil {
		return err
	}
	// 对账读数表的软删幽灵行（历史上 stale prune 留下的）：一并删净
	if err := db.Exec(
		"DELETE FROM nasub_settlement_reconcile WHERE deleted_at <> 0",
	).Error; err != nil {
		return err
	}
	return db.Create(&common.Migration{Version: version}).Error
}
