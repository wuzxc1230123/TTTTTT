package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 后台「密钥管理」（配置与运维目录）上线，三件事：
//
//  1. sys_api 9646-9652 登记（清单/渠道明细/请求日志/停启/撤下/重推/测试
//     七个端点——清场迁移 `DELETE sys_api WHERE id >= 9500` 之后号段腾空）；
//  2. 菜单「配置与运维 9547 → 密钥管理 9588 + 按钮位 9589-9592」播种
//     （9588-9592 同在清场迁移的删除清单里，链序在其后）；
//  3. sys_role_menu 授权 admin（admin 账号在 AuthCheckRole 里豁免 Enforce）。
//
// 服务面（apis.AdminSupplyKeys）无可见域过滤：路由层 SupplierGuard 挡供应
// 商，与工作台面（/nasub/keys，WorkbenchGuard）互为反面。无表结构变更。
//
// 原名 1836000000000_nasub_admin_keys.go：注册键是文件名前 13 位
// （GetFilename 截断），与 1836000000000_nasub_key_log_index.go 同键——
// 包内 init 按文件名序执行，key_log_index 后注册把本迁移从 registry 里
// 静默覆盖，于是 sys_migration 记的是 key_log_index 的完成行，本迁移从未
// 跑过：菜单 9588、按钮 9589-9592、sys_api 9646-9652 全都不在库里，页面
// 在前端已经就位（views/nasub/admin/keys），配置与运维里却没有入口。改名
// 挪到 1841 号位以独立键注册，对已跑过 1836（key_log_index）的库成为待执
// 行迁移重新落库；内容幂等（upsert + NOT EXISTS），新库照常一次到位。
// 同前缀冲突自此由 version_prefix_unique_test.go 在提交层面拦下。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1841000000000NasubAdminKeys)
}

const (
	nasubAdminKeysMenu    = 9588 // 密钥管理（页面）
	nasubAdminKeysBtnBase = 9589 // 按钮位段（4 个）
	nasubAdminKeysApiBase = 9646 // sys_api id 段（7 个端点）
)

func _1841000000000NasubAdminKeys(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		apis := []adminmodels.SysApi{
			{Id: nasubAdminKeysApiBase, Handle: "go-admin/app/nasub/apis.AdminSupplyKeys.List", Title: "全部密钥清单", Path: "/api/v1/nasub/admin/keys", Type: "SYS", Action: "GET"},
			{Id: nasubAdminKeysApiBase + 1, Handle: "go-admin/app/nasub/apis.AdminSupplyKeys.Channels", Title: "密钥渠道明细", Path: "/api/v1/nasub/admin/keys/:submitId/channels", Type: "SYS", Action: "GET"},
			{Id: nasubAdminKeysApiBase + 2, Handle: "go-admin/app/nasub/apis.AdminSupplyKeys.Logs", Title: "密钥请求日志", Path: "/api/v1/nasub/admin/keys/:submitId/logs", Type: "SYS", Action: "GET"},
			{Id: nasubAdminKeysApiBase + 3, Handle: "go-admin/app/nasub/apis.AdminSupplyKeys.KeyStatus", Title: "密钥停用启用", Path: "/api/v1/nasub/admin/keys/status", Type: "SYS", Action: "POST"},
			{Id: nasubAdminKeysApiBase + 4, Handle: "go-admin/app/nasub/apis.AdminSupplyKeys.Offline", Title: "密钥撤下", Path: "/api/v1/nasub/admin/keys/offline", Type: "SYS", Action: "POST"},
			{Id: nasubAdminKeysApiBase + 5, Handle: "go-admin/app/nasub/apis.AdminSupplyKeys.Repush", Title: "密钥配置重推", Path: "/api/v1/nasub/admin/keys/repush", Type: "SYS", Action: "POST"},
			{Id: nasubAdminKeysApiBase + 6, Handle: "go-admin/app/nasub/apis.AdminSupplyKeys.TestRow", Title: "密钥渠道测试", Path: "/api/v1/nasub/admin/keys/channel-test", Type: "SYS", Action: "POST"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 2. 菜单：「配置与运维 9547 → 密钥管理 9588 + 按钮位」----
		menu := func(m adminmodels.SysMenu) error {
			return upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", m.MenuId, &m)
		}
		page := adminmodels.SysMenu{MenuId: nasubAdminKeysMenu, MenuName: "NaSubAdminKeys",
			Title: "密钥管理", Icon: "lock", Path: "/nasub/admin/keys",
			Paths:    "/0/" + strconv.Itoa(nasubAdminOpsDir) + "/" + strconv.Itoa(nasubAdminKeysMenu),
			MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/keys/index",
			Sort: 60, Visible: "0", IsFrame: "1"}
		if err := menu(page); err != nil {
			return err
		}
		buttons := []adminmodels.SysMenu{
			{MenuId: nasubAdminKeysBtnBase, MenuName: "NaSubAdminKeysStatus", Title: "停用启用", MenuType: "F", ParentId: nasubAdminKeysMenu, Permission: "nasub:adminkeys:status", Sort: 1, Visible: "0", IsFrame: "1"},
			{MenuId: nasubAdminKeysBtnBase + 1, MenuName: "NaSubAdminKeysOffline", Title: "撤下", MenuType: "F", ParentId: nasubAdminKeysMenu, Permission: "nasub:adminkeys:offline", Sort: 2, Visible: "0", IsFrame: "1"},
			{MenuId: nasubAdminKeysBtnBase + 2, MenuName: "NaSubAdminKeysRepush", Title: "配置重推", MenuType: "F", ParentId: nasubAdminKeysMenu, Permission: "nasub:adminkeys:repush", Sort: 3, Visible: "0", IsFrame: "1"},
			{MenuId: nasubAdminKeysBtnBase + 3, MenuName: "NaSubAdminKeysTest", Title: "渠道测试", MenuType: "F", ParentId: nasubAdminKeysMenu, Permission: "nasub:adminkeys:test", Sort: 4, Visible: "0", IsFrame: "1"},
		}
		for i := range buttons {
			buttons[i].Paths = page.Paths + "/" + strconv.Itoa(buttons[i].MenuId)
			if err := menu(buttons[i]); err != nil {
				return err
			}
		}

		// ---- 3. 授权：菜单与按钮位授 admin（admin 账号豁免 Enforce）----
		var admin adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
			return err // 基础种子必然建 admin 角色；缺角色说明库未初始化
		}
		menuIDs := []int{page.MenuId,
			buttons[0].MenuId, buttons[1].MenuId, buttons[2].MenuId, buttons[3].MenuId}
		for _, id := range menuIDs {
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				admin.RoleId, id, admin.RoleId, id).Error; err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
