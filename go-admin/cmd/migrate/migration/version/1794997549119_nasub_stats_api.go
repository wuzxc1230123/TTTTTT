package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 数据看板接口：GET /api/v1/nasub/stats。首页按站点显示指标与消耗分布，
// 供应商（工作台首页）与管理侧角色都授——数据范围由 scope 决定。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549119NasubStatsAPI)
}

func _1794997549119NasubStatsAPI(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		row := adminmodels.SysApi{Id: nasubApiP2Base + 29, Handle: "go-admin/app/nasub/apis.ReadSide.Stats",
			Title: "数据看板", Path: "/api/v1/nasub/stats", Type: "SYS", Action: "GET"}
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
		for _, key := range []string{roleNasubSuper, roleNasubAdmin, roleNasubPortal} {
			if err := tx.Exec(
				"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
				key, row.Path, row.Action, key, row.Path, row.Action).Error; err != nil {
				return err
			}
			_ = roleID(key)
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
