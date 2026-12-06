package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 结算读侧两接口补登记：settle-items（登记结账弹窗的按渠道勾选行）与
// statement（对账单导出）。路由自 P3 起就有，但从未进 sys_api/casbin——
// 此前只有 rolekey=admin 能过（AuthCheckRole 对 admin 直通）。随弹窗恢复
// 一并补上；后台可见面走 admin 的 sys_role_menu 固化口径（1800700000000）。
// reconciliation 路由无任何调用方，已随死代码拆除，不在此列。
// 接口 id 9562-9563（P2 段 9560 之后，9561 为数据预警）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1796600000000NasubSettleReadApi)
}

func _1796600000000NasubSettleReadApi(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		apis := []adminmodels.SysApi{
			{Id: 9562, Handle: "go-admin/app/nasub/apis.Suppliers.GetSettleItems", Title: "按渠道结算行",
				Path: "/api/v1/nasub/users/:id/settle-items", Type: "SYS", Action: "GET"},
			{Id: 9563, Handle: "go-admin/app/nasub/apis.Suppliers.ExportStatement", Title: "导出对账单",
				Path: "/api/v1/nasub/users/:id/statement", Type: "SYS", Action: "GET"},
		}
		for _, row := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", row.Id, &row); err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
