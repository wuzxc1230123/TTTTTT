package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 全量分类目录端点上线（GET /api/v1/nasub/channel-type-options），工作台
// 「密钥管理」页的分类筛选候选从上号白名单（/upload-options，只回接得了
// 单的分类）换成全量目录——筛选看的是历史提交，分类退场（停用/规则撤
// 下）也要能筛。两件事一次做全（同 1843000000000 的口径）：
//
//  1. sys_api 9677 登记（顺延一号）；
//  2. casbin_rule 播种：「供应商」「子供应商」两角色 × GET 策略行。
//
// 路由挂 WorkbenchGuard+ActiveGuard（keys.go），复用管理面 ChannelTypes.List
// 处理器（启用 + 停用全出），管理面路由本身不动。
//
// 幂等：upsert、NOT EXISTS 播策略；角色未播种（迁移链未跑全）时零行通
// 过，角色管理页可后补。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1875000000000NasubChannelTypeOptionsEndpoint)
}

const nasubChannelTypeOptionsApi = 9677 // sys_api id：全量分类目录端点

func _1875000000000NasubChannelTypeOptionsEndpoint(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		api := adminmodels.SysApi{
			Id: nasubChannelTypeOptionsApi, Handle: "go-admin/app/nasub/apis.ChannelTypes.List",
			Title: "全量分类目录（工作台筛选候选）", Path: "/api/v1/nasub/channel-type-options",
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
