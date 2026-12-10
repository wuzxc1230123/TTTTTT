package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 站点日志回补端点上线：把同步欠账水位手工压回 from——同步窗口（
// [游标−重叠, now]）之外的迟到行（站点时钟回拨/备份恢复/补录的历史用量）
// 借现成的追账机制捞回。只登记 sys_api 9676：路由在 admin 面（SupplierGuard
// + Audit），admin 账号豁免 Enforce，其余角色不授——要授权时在角色页从
// sys_api 清单勾选即可。
//
// 幂等：upsert。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1870000000000NasubSiteLogBackfill)
}

// nasubSiteBackfillApi 是日志回补的 sys_api 号位（接 9675 之后）。
const nasubSiteBackfillApi = 9676

func _1870000000000NasubSiteLogBackfill(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		api := adminmodels.SysApi{
			Id:     nasubSiteBackfillApi,
			Handle: "go-admin/app/nasub/apis.Sites.LogBackfill",
			Title:  "站点日志回补",
			Path:   "/api/v1/nasub/sites/:id/log-backfill",
			Type:   "SYS", Action: "POST",
		}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
