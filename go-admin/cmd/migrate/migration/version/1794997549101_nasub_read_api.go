package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 读侧细分路径的接口登记与白名单补齐：P3 实现的 logs/groups|export，
// 路径随实现补登（设计 §4.9 分阶段种子）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549101NasubReadApi)
}

func _1794997549101NasubReadApi(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		apis := []adminmodels.SysApi{
			{Id: nasubApiP2Base + 27, Handle: "go-admin/app/nasub/apis.ReadSide.LogsGroups", Title: "日志分组列表", Path: "/api/v1/nasub/logs/groups", Type: "SYS", Action: "GET"},
			{Id: nasubApiP2Base + 28, Handle: "go-admin/app/nasub/apis.ReadSide.LogsExport", Title: "导出日志", Path: "/api/v1/nasub/logs/export", Type: "SYS", Action: "GET"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}
		// 白名单：三个模板角色共用读侧；brand 免鉴权无需策略
		for _, role := range []string{roleNasubSuper, roleNasubAdmin, roleNasubPortal} {
			for _, a := range apis {
				if err := tx.Exec(
					"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
					role, a.Path, a.Action, role, a.Path, a.Action).Error; err != nil {
					return err
				}
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
