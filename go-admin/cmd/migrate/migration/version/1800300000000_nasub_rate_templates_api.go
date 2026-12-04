package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 工作台折扣页改版（一行一个「启用的渠道模板」，参考折扣/申请折扣 +
// 名字/站点筛选）新增的接口登记：GET /api/v1/nasub/portal/rate-applies/
// templates。页面菜单 9613 沿用，不动；两个工作台角色补 casbin 策略
// （子供应商角色按设计裁掉了折扣页，不授）。
//
// 幂等：接口 upsert、策略 NOT EXISTS。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1800300000000NasubRateTemplatesApi)
}

// nasubRateTemplatesApiId 紧跟折扣段（9572-9575）之后的空位。
const nasubRateTemplatesApiId = 9576

func _1800300000000NasubRateTemplatesApi(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		api := adminmodels.SysApi{Id: nasubRateTemplatesApiId,
			Handle: "go-admin/app/nasub/apis.RateApplies.ListOwnRateTemplates",
			Title:  "启用渠道模板的折扣信息", Path: "/api/v1/nasub/portal/rate-applies/templates",
			Type: "SYS", Action: "GET"}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}
		for _, key := range []string{roleNasubPortal, roleNasubPortalMaster} {
			if err := tx.Exec(
				"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
				key, api.Path, api.Action, key, api.Path, api.Action).Error; err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
