package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 补登号池的日志同步接口（设计文档 §4.3 的 sync 族），并挂到号池菜单的
// sys_menu_api_rule。v1.4 的设计说明：菜单与接口随实现阶段分批落种子，
// 本迁移对应 P1d。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549098NasubSyncApi)
}

func _1794997549098NasubSyncApi(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		apis := []adminmodels.SysApi{
			{Id: nasubApiBaseId + 7, Handle: "go-admin/app/nasub/apis.Pools.GetSync", Title: "号池同步状态", Path: "/api/v1/nasub/pools/:id/sync", Type: "SYS", Action: "GET"},
			{Id: nasubApiBaseId + 8, Handle: "go-admin/app/nasub/apis.Pools.SetSync", Title: "设置号池同步", Path: "/api/v1/nasub/pools/:id/sync", Type: "SYS", Action: "PUT"},
			{Id: nasubApiBaseId + 9, Handle: "go-admin/app/nasub/apis.Pools.ResetSync", Title: "清空并重新同步", Path: "/api/v1/nasub/pools/:id/sync/reset", Type: "SYS", Action: "POST"},
			{Id: nasubApiBaseId + 10, Handle: "go-admin/app/nasub/apis.Pools.ListConflicts", Title: "号池同步冲突", Path: "/api/v1/nasub/pools/:id/conflicts", Type: "SYS", Action: "GET"},
			{Id: nasubApiBaseId + 11, Handle: "go-admin/app/nasub/apis.Pools.ResolveConflict", Title: "处理同步冲突", Path: "/api/v1/nasub/pools/:id/conflicts/resolve", Type: "SYS", Action: "POST"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}
		var ids []int
		for _, a := range apis {
			ids = append(ids, a.Id)
		}

		// 挂到号池菜单：幂等追加关联（保留 1794997549097 建的 6 条，不重建整表）
		if err := tx.Exec(
			"INSERT INTO sys_menu_api_rule (sys_menu_menu_id, sys_api_id) SELECT ?, a.id FROM sys_api a "+
				"WHERE a.id IN ? AND NOT EXISTS (SELECT 1 FROM sys_menu_api_rule r WHERE r.sys_menu_menu_id = ? AND r.sys_api_id = a.id)",
			nasubPoolsMenuId, ids, nasubPoolsMenuId,
		).Error; err != nil {
			return err
		}

		// casbin：沿 1794997549097 的口径授给「全部数据」模板
		for _, a := range apis {
			if err := tx.Exec(
				"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
				roleNasubSuper, a.Path, a.Action, roleNasubSuper, a.Path, a.Action,
			).Error; err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
