package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 上号选项端点上线（GET /api/v1/nasub/upload-options），修上传密钥页对供
// 应商的 403「对不起，您没有该接口访问权限，请联系管理员」，两件事一次
// 做全：
//
//  1. sys_api 9655 登记（9654 已被请求日志管理取走，顺延一号）；
//  2. casbin_rule 播种：「供应商」「子供应商」两角色 × GET 策略行。
//
// 根因：上传页原先借管理面 GET /api/v1/nasub/channel-types?upload=true 取
// 分类候选——那条路由挂着 SupplierGuard（供应商一律 403，casbin 也无工作
// 台策略行），keys 组其它端点的策略行 1832000000000-1834000000000 都补
// 过，唯独这第一跳走错了门。现在候选有了工作台自己的门：路由挂
// WorkbenchGuard+ActiveGuard（keys.go），返回的只有接得了单的分类（启用
// 站点 × 启用规则 × 有可推模型 × 有类型码），不是管理目录。
//
// 为什么不是 1839000000000：那版已可能在开发库上跑过（版本行已记），
// 追加而非改写（同 1832000000000 的口径）。
//
// 幂等：upsert、NOT EXISTS 播策略；角色未播种（迁移链未跑全）时零行通
// 过，角色管理页可后补。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1843000000000NasubUploadOptionsEndpoint)
}

const nasubUploadOptionsApi = 9655 // sys_api id：上号选项端点

func _1843000000000NasubUploadOptionsEndpoint(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		api := adminmodels.SysApi{
			Id: nasubUploadOptionsApi, Handle: "go-admin/app/nasub/apis.SupplyKeys.Options",
			Title: "上号选项（上传页分类候选）", Path: "/api/v1/nasub/upload-options",
			Type: "SYS", Action: "GET",
		}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}

		// ---- 2. casbin 策略：两工作台角色 × GET ----
		var roles []adminmodels.SysRole
		if err := tx.Where("role_key IN ?", []string{models.RoleKeyPortal, models.RoleKeyPortalSub}).
			Find(&roles).Error; err != nil {
			return err
		}
		for _, role := range roles {
			if err := tx.Exec(
				"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, 'GET', '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2='GET')",
				role.RoleKey, api.Path, role.RoleKey, api.Path).Error; err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
