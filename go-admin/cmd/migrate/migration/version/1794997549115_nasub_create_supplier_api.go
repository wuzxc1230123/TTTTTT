package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「创建供应商」接口登记：POST /api/v1/nasub/users 一步建号并赋工作台
// 角色。后台走 admin 的 sys_role_menu 固化口径（AuthCheckRole 豁免
// Enforce）；工作台角色不授（供应商不能建供应商）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549115NasubCreateSupplierAPI)
}

func _1794997549115NasubCreateSupplierAPI(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		row := adminmodels.SysApi{Id: nasubApiP2Base + 27, Handle: "go-admin/app/nasub/apis.Suppliers.CreateSupplier",
			Title: "创建供应商", Path: "/api/v1/nasub/users", Type: "SYS", Action: "POST"}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", row.Id, &row); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
