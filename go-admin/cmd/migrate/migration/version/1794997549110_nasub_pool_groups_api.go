package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 模板表单的分组下拉数据源：GET /nasub/pools/:id/groups 读所选站点远端
// new-api 的分组列表。使用方是模板页，可见面走 admin 的 sys_role_menu
// 固化口径（1800700000000），admin 账号豁免 Enforce。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549110NasubPoolGroupsApi)
}

func _1794997549110NasubPoolGroupsApi(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		apis := []adminmodels.SysApi{
			{Id: nasubApiP2Base + 48, Handle: "go-admin/app/nasub/apis.Pools.Groups", Title: "站点远端分组列表", Path: "/api/v1/nasub/pools/:id/groups", Type: "SYS", Action: "GET"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
