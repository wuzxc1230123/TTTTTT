package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 工作台「请求日志」页（渠道目录）上线，四件事一次做全：
//
//  1. sys_api 9656 登记（GET /api/v1/nasub/portal/logs——上号选项 9655 已
//     占用，顺延一号）；
//  2. casbin_rule 播种：「供应商」「子供应商」两角色 × GET 策略行——
//     工作台路由不在 CasbinExclude，AuthCheckRole 对非 admin 账号按显式
//     策略行放行（口径与 1832000000000 / 1843000000000 相同）；
//  3. 菜单「渠道 9584 → 请求日志 9587」播种（9587 在清场迁移的删除号段
//     里早已腾空，链序在其后）；
//  4. sys_role_menu 授权两个工作台角色。
//
// 可见口径写在服务端（ownerScope）：供应商（Level 1）= 自己 + 名下子供应
// 商（sys_user.create_by 链），子供应商（Level 3）= 仅自己——页面同后台
// 「请求日志管理」一个面板，数据面两端各自成门（后台 SupplierGuard、这
// 里 WorkbenchGuard）。只读页，无按钮位。
//
// 幂等：upsert、NOT EXISTS 播策略与授权；角色未播种（迁移链未跑全）时
// 零行通过，角色管理页可后补。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1844000000000NasubPortalLogsMenu)
}

const (
	nasubPortalLogsMenu    = 9587 // 请求日志（工作台页面）
	nasubPortalLogsApiBase = 9656 // sys_api id
)

func _1844000000000NasubPortalLogsMenu(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		api := adminmodels.SysApi{
			Id: nasubPortalLogsApiBase, Handle: "go-admin/app/nasub/apis.SupplyKeys.PortalLogs",
			Title: "我的请求日志明细", Path: "/api/v1/nasub/portal/logs", Type: "SYS", Action: "GET",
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

		// ---- 3. 菜单：「渠道 9584 → 请求日志 9587」----
		// 目录由 1831000000000 播种；缺行说明迁移链断裂
		var dir adminmodels.SysMenu
		if err := tx.Where("menu_id = ?", nasubChannelDir).First(&dir).Error; err != nil {
			return err
		}
		page := adminmodels.SysMenu{MenuId: nasubPortalLogsMenu, MenuName: "NaSubPortalRequestLogs",
			Title: "请求日志", Icon: "documentation", Path: "/nasub/portal/logs",
			Paths:    dir.Paths + "/" + strconv.Itoa(nasubPortalLogsMenu),
			MenuType: "C", ParentId: nasubChannelDir, Component: "/nasub/portal/logs/index",
			Sort: 2, Visible: "0", IsFrame: "1"}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}

		// ---- 4. 授权：菜单授两个工作台角色 ----
		for _, role := range roles {
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				role.RoleId, page.MenuId, role.RoleId, page.MenuId).Error; err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
