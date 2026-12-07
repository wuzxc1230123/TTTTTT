package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 账单「折扣审批中」标记（结算弹窗可见）：冻结时点该分组的归属人或其总代
// 有待审批的折扣申请，本张账单按现价冻结、审批通过后自下一张账起才变——
// 标记让供应商核对时知道「这张的折扣会变」。存量行按 false 读（无标记 =
// 冻结时没有待审批申请或早于本列存在）。AutoMigrate 补列即幂等。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1807500000000NasubBillRatePending)
}

func _1807500000000NasubBillRatePending(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.SettleBill{}); err != nil {
		return err
	}
	return db.Create(&common.Migration{Version: version}).Error
}
