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
// 此前只有 rolekey=admin 能过（AuthCheckRole 对 admin 直通），nasub 两角色
// 一直 403。随弹窗恢复一并补上，授予后台两角色。reconciliation 路由无任何
// 调用方，已随死代码拆除，不在此列。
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
			for _, key := range []string{roleNasubSuper, roleNasubAdmin} {
				if err := tx.Exec(
					"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
					key, row.Path, row.Action, key, row.Path, row.Action).Error; err != nil {
					return err
				}
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
