package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 结算面的家族视角与账单用量下钻，两件事只落登记（无表结构变化）：
//
//  1. sys_api 9674 登记（GET /api/v1/nasub/settlements/:id/usages——账单
//     用量下钻：该账单日里「站点 × 渠道 × 模型」的消耗明细；9673 已被
//     结算单清单占用，顺延一号）。管理端面按家族出账单与结算单的口径变
//     化在服务层（SupplierSettlements 家族化、ListOrders 的 includeSubs），
//     端点路径不变，无需新登记；
//  2. sys_api 9675 登记（GET /api/v1/nasub/portal/settlements/:id/usages
//     ——工作台同款下钻，可见面服务端写死为调用者）。
//
// 幂等：upsert。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1857000000000NasubSettlementFamilyUsages)
}

const (
	nasubBillUsagesApi       = 9674 // GET /nasub/settlements/:id/usages（账单用量下钻）
	nasubPortalBillUsagesApi = 9675 // GET /nasub/portal/settlements/:id/usages（工作台同款）
)

func _1857000000000NasubSettlementFamilyUsages(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		apis := []adminmodels.SysApi{
			{Id: nasubBillUsagesApi, Handle: "go-admin/app/nasub/apis.Settlements.BillUsages",
				Title: "账单用量下钻", Path: "/api/v1/nasub/settlements/:id/usages", Type: "SYS", Action: "GET"},
			{Id: nasubPortalBillUsagesApi, Handle: "go-admin/app/nasub/apis.Settlements.PortalBillUsages",
				Title: "我的账单用量下钻", Path: "/api/v1/nasub/portal/settlements/:id/usages", Type: "SYS", Action: "GET"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
