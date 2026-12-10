package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「结算记录」页换内容：从全库日账单换成结算单清单（只显示已结算的数
// 据——每行一次「结算」动作，行上弹窗看母表 + 关联账单 + 子表并可修改
// 汇率/结算金额/备注），供应商结算弹窗同步加「结算日志」页签（同源端
// 点、按供应商收窄）。页面与按钮位（9651/9656/9657）都已就位，这里只
// 登记清单读端点：
//
//  1. sys_api 9673 登记（GET /api/v1/nasub/settlements/orders——9670-
//     9672 已被结算/结算单视图/结算单修改占用，顺延一号）。
//
// 没有建表/加列（结算单两张表 1854000000000 已落），没有新按钮（查看是
// 页面能力，修改按钮 9657 已授）。幂等：upsert。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1855000000000NasubSettlementOrdersList)
}

const nasubSettlementOrdersListApi = 9673 // GET /nasub/settlements/orders（结算单清单）

func _1855000000000NasubSettlementOrdersList(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		api := adminmodels.SysApi{
			Id: nasubSettlementOrdersListApi, Handle: "go-admin/app/nasub/apis.Settlements.OrderList",
			Title: "结算单清单", Path: "/api/v1/nasub/settlements/orders", Type: "SYS", Action: "GET",
		}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
