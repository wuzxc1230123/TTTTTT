package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 账单结算标记列收紧：nasub_settlement_bill.settlement_id 的 NULL 行归零、
// 列收成 NOT NULL DEFAULT 0（模型 tag 同步补 not null/default）。老库该列
// 可空——1854000000000 用 AutoMigrate 给已有账单的表补列，存量行落了
// NULL：界面按「未结算」显示（扫描 NULL→0、LEFT JOIN 挂不上结算单），结
// 算事务里的守卫回填却只认「settlement_id = 0」，NULL 行改不动、影响行数
// 对不上，整单回滚还报「部分账单刚被别的结算抢先结掉了」——把人往并发冲
// 突上引，实际是数据形态问题。先 UPDATE 归零（strict 模式下 MODIFY 成
// NOT NULL 遇 NULL 行直接报错），再 AutoMigrate 按新 tag 改列。幂等：
// UPDATE 按行归零、AutoMigrate 幂等。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1860000000000NasubBillSettlementDefault)
}

func _1860000000000NasubBillSettlementDefault(db *gorm.DB, version string) error {
	if err := db.Exec("UPDATE nasub_settlement_bill SET settlement_id = 0 WHERE settlement_id IS NULL").Error; err != nil {
		return err
	}
	if err := db.AutoMigrate(&models.SettlementBill{}); err != nil {
		return err
	}
	return db.Create(&common.Migration{Version: version}).Error
}
