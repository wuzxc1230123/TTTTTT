package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 上游域名特批名单（nasub_upstream_grant，方案决策点 D5）：管理员逐 host
// 特批 Azure / AWS Claude 代理之外的上游地址，事由（note）随行留痕；授予与
// 撤销都写审计。特批只放宽「官方域」白名单，粘贴校验的走私语法拒绝与内网/
// 回环拒绝原样生效。路由挂 SupplierGuard + Audit：供应商进不了后台，改名单
// 的动作在审计里。
//
// sys_api 9549-9551（nasub 段的空号）：特批名单的查/增/删。不写 casbin：
// admin 角色不走 AuthCheckRole（JWT rolekey 免检），供应商角色绝不该有——
// SupplierGuard 是硬边界，配置层不参与。AutoMigrate 补表即幂等；upsert
// 让 sys_api 行在漂移后可修复。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1808200000000NasubUpstreamGrant)
}

const upstreamGrantApiBase = 9549 // sys_api 段的空号（9549-9551）

func _1808200000000NasubUpstreamGrant(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.UpstreamGrant{}); err != nil {
			return err
		}
		apis := []adminmodels.SysApi{
			{Id: upstreamGrantApiBase, Handle: "go-admin/app/nasub/apis.UpstreamGrants.List",
				Title: "特批上游域名清单", Path: "/api/v1/nasub/upstream-grants", Type: "SYS", Action: "GET"},
			{Id: upstreamGrantApiBase + 1, Handle: "go-admin/app/nasub/apis.UpstreamGrants.Create",
				Title: "特批上游域名登记", Path: "/api/v1/nasub/upstream-grants", Type: "SYS", Action: "POST"},
			{Id: upstreamGrantApiBase + 2, Handle: "go-admin/app/nasub/apis.UpstreamGrants.Remove",
				Title: "撤销特批上游域名", Path: "/api/v1/nasub/upstream-grants/:id", Type: "SYS", Action: "DELETE"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
