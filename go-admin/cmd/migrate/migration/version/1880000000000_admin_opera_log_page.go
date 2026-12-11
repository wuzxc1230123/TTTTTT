package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「系统管理 → 操作日志」页恢复上线（1797000000000 曾随上游遗留子菜单一并
// 下线，只删了查询面，sys_opera_log 表与写入链路一直在）。三件事：
//
//  1. sys_api 9678 登记（GET /api/v1/sys-opera-log，路径沿用旧登记名；
//     详情弹窗直接读行内字段，不开 :id）；
//  2. 菜单「系统管理 2 → 操作日志 216」播种（216 是当年被删的操作日志
//     页面号位，这里原地重建；清单允许删过又重建）；
//  3. sys_role_menu 授权 admin（admin 账号在 AuthCheckRole 里豁免
//     Enforce，其余角色没有 casbin 策略，天然 403——页面就是管理员专属，
//     不设按钮位，无 casbin 行）。
//
// 幂等：upsert、NOT EXISTS 授权。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1880000000000AdminOperaLogPage)
}

const (
	operaLogMenuId = 216 // 操作日志（页面），复用 1797000000000 删掉的号位
	operaLogApiId  = 9678
)

func _1880000000000AdminOperaLogPage(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		apiRow := adminmodels.SysApi{
			Id: operaLogApiId, Handle: "go-admin/app/admin/apis.SysOperaLog.GetPage",
			Title: "操作日志查询", Path: "/api/v1/sys-opera-log", Type: "SYS", Action: "GET",
		}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apiRow.Id, &apiRow); err != nil {
			return err
		}

		// ---- 2. 菜单：「系统管理 2 → 操作日志 216」----
		// 目录是基础种子；缺行说明迁移链断裂
		var dir adminmodels.SysMenu
		if err := tx.Where("menu_id = ?", 2).First(&dir).Error; err != nil {
			return err
		}
		page := adminmodels.SysMenu{MenuId: operaLogMenuId, MenuName: "SysOperaLogManage",
			Title: "操作日志", Icon: "monitor", Path: "/admin/sys-opera-log",
			Paths:    dir.Paths + "/" + strconv.Itoa(operaLogMenuId),
			MenuType: "C", ParentId: 2, Component: "/admin/sys-opera-log/index",
			Sort: 40, Visible: "0", IsFrame: "1"}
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
