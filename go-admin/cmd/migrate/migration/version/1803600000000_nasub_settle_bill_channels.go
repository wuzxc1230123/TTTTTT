package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 账单的渠道消耗明细表（nasub_settle_bill_channel）：每日出账在落批次账单的
// 同一事务里为每张账单冻结逐渠道的期初/期末读数与面额，登记结账弹窗点击
// 账单日即可展开逐渠道消耗。只建表——明细行由出账写入，不做历史回填
// （存量账单无逐渠道读数可回填，展开时留空态）。
// 明细读接口 id 9590（P2 段 9586 之后）登记入库；admin 在 AuthCheckRole
// 里豁免 Enforce，后台可见面走 admin 的 sys_role_menu 固化口径
// （1800700000000），无需 casbin 行。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1803600000000NasubSettleBillChannels)
}

func _1803600000000NasubSettleBillChannels(db *gorm.DB, version string) error {
	// 建表：MySQL 的 DDL 隐式提交，不进事务。
	if err := db.AutoMigrate(&models.SettleBillChannel{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		row := adminmodels.SysApi{Id: 9590, Handle: "go-admin/app/nasub/apis.Suppliers.GetSettleBillChannels",
			Title: "账单渠道消耗明细", Path: "/api/v1/nasub/users/:id/settle-items/:billId/channels",
			Type: "SYS", Action: "GET"}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", row.Id, &row); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
