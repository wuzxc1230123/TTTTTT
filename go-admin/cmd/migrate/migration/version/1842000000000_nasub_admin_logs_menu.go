package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 后台「请求日志管理」（配置与运维目录）上线，三件事：
//
//  1. sys_api 9654 登记（GET /api/v1/nasub/admin/logs——跨提交跨站点的
//     全局消费明细，9653 渠道管理已用，顺延一号）；
//  2. 菜单「配置与运维 9547 → 请求日志管理 9595」播种（9595 在清场迁移
//     的删除号段里早已腾空，链序在其后）；
//  3. sys_role_menu 授权 admin（admin 账号在 AuthCheckRole 里豁免 Enforce）。
//
// 服务面（apis.AdminSupplyKeys.AdminLogs）是全局平铺明细：与密钥管理页
// 「按提交收窄」的请求日志互为补充。只读页，无按钮位（翻页走游标，不是
// 按钮权限）。角色本身不授任何菜单——管理员之外无人可用（路由层
// SupplierGuard 挡供应商）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1842000000000NasubAdminLogsMenu)
}

const (
	nasubAdminLogsMenu    = 9595 // 请求日志管理（页面）
	nasubAdminLogsApiBase = 9654 // sys_api id
)

func _1842000000000NasubAdminLogsMenu(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		apiRow := adminmodels.SysApi{
			Id: nasubAdminLogsApiBase, Handle: "go-admin/app/nasub/apis.AdminSupplyKeys.AdminLogs",
			Title: "请求日志全局明细", Path: "/api/v1/nasub/admin/logs", Type: "SYS", Action: "GET",
		}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apiRow.Id, &apiRow); err != nil {
			return err
		}

		// ---- 2. 菜单：「配置与运维 9547 → 请求日志管理 9595」----
		// 目录由 1809000000000 播种；缺行说明迁移链断裂
		var dir adminmodels.SysMenu
		if err := tx.Where("menu_id = ?", nasubAdminOpsDir).First(&dir).Error; err != nil {
			return err
		}
		page := adminmodels.SysMenu{MenuId: nasubAdminLogsMenu, MenuName: "NaSubAdminLogs",
			Title: "请求日志管理", Icon: "chart", Path: "/nasub/admin/logs",
			Paths:    dir.Paths + "/" + strconv.Itoa(nasubAdminLogsMenu),
			MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/logs/index",
			Sort: 65, Visible: "0", IsFrame: "1"}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}

		// ---- 3. 授权：授 admin（admin 账号豁免 Enforce）----
		var admin adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
			return err // 基础种子必然建 admin 角色；缺角色说明库未初始化
		}
		if err := tx.Exec(
			"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
			admin.RoleId, page.MenuId, admin.RoleId, page.MenuId).Error; err != nil {
			return err
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
