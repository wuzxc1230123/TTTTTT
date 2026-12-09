package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 上传密钥的查询面与工作台授权收口，三件事一次做全：
//
//  1. sys_api 9637-9638 登记（我的密钥清单 GET /nasub/keys、一次提交的
//     渠道任务明细 GET /nasub/keys/:submitId/channels——9636 已被上传
//     端点取走）；
//  2. casbin_rule 播种：工作台路由不在 CasbinExclude 豁免表，AuthCheckRole
//     对非 admin 账号按显式策略行放行——「供应商」「子供应商」两角色没有
//     任何 casbin 行的话，上传密钥整页（连 POST 都）会被 403 挡死。这里把
//     工作台三端点（上传 POST + 清单 GET + 明细 GET）给两角色补上策略行，
//     菜单授权（1831000000000）才能真正落到可用；
//  3. 幂等：upsert、NOT EXISTS 播策略；角色未播种（迁移链未跑全）时零行
//     通过，角色管理页可后补。
//
// 为什么不并入 1831000000000：那版已可能在开发库上跑过，追加而非改写。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1832000000000NasubKeyQueries)
}

const (
	nasubSupplyKeysListApi = 9637 // sys_api id：清单端点
	nasubSupplyKeysChanApi = 9638 // sys_api id：渠道明细端点
)

// nasubWorkbenchRoutes 是供应商工作台的全部端点：上传（9636 的路由）与
// 两个查询。工作台角色靠这些显式策略行过 AuthCheckRole。
var nasubWorkbenchRoutes = []struct{ Path, Method string }{
	{Path: "/api/v1/nasub/keys", Method: "POST"},
	{Path: "/api/v1/nasub/keys", Method: "GET"},
	{Path: "/api/v1/nasub/keys/:submitId/channels", Method: "GET"},
}

func _1832000000000NasubKeyQueries(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		apis := []adminmodels.SysApi{
			{Id: nasubSupplyKeysListApi, Handle: "go-admin/app/nasub/apis.SupplyKeys.List", Title: "我的密钥清单", Path: "/api/v1/nasub/keys", Type: "SYS", Action: "GET"},
			{Id: nasubSupplyKeysChanApi, Handle: "go-admin/app/nasub/apis.SupplyKeys.Channels", Title: "提交的渠道任务明细", Path: "/api/v1/nasub/keys/:submitId/channels", Type: "SYS", Action: "GET"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 2. casbin 策略：两工作台角色 × 三端点 ----
		var roles []adminmodels.SysRole
		if err := tx.Where("role_key IN ?", []string{models.RoleKeyPortal, models.RoleKeyPortalSub}).
			Find(&roles).Error; err != nil {
			return err
		}
		for _, role := range roles {
			for _, r := range nasubWorkbenchRoutes {
				if err := tx.Exec(
					"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
					role.RoleKey, r.Path, r.Method, role.RoleKey, r.Path, r.Method).Error; err != nil {
					return err
				}
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
