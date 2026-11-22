package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 模板表单的分组下拉数据源：GET /nasub/pools/:id/groups 读所选号池远端
// new-api 的分组列表。只给「全部数据」的上号管理员（模板页的使用者）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549110NasubPoolGroupsApi)
}

func _1794997549110NasubPoolGroupsApi(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		apis := []adminmodels.SysApi{
			{Id: nasubApiP2Base + 48, Handle: "go-admin/app/nasub/apis.Pools.Groups", Title: "号池远端分组列表", Path: "/api/v1/nasub/pools/:id/groups", Type: "SYS", Action: "GET"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}
		for _, a := range apis {
			if err := tx.Exec(
				"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
				roleNasubSuper, a.Path, a.Action, roleNasubSuper, a.Path, a.Action).Error; err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
