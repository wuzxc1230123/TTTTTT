package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「创建供应商」接口登记：POST /api/v1/nasub/users 一步建号并赋工作台
// 角色。后台两角色放行；工作台角色不授（供应商不能建供应商）。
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
		roleID := func(key string) int {
			var r adminmodels.SysRole
			if err := tx.Where("role_key = ?", key).First(&r).Error; err != nil {
				return 0
			}
			return r.RoleId
		}
		for _, key := range []string{roleNasubSuper, roleNasubAdmin} {
			if id := roleID(key); id > 0 {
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
