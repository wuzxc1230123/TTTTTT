package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 后台「失联渠道」（配置与运维目录）上线，三件事：
//
//  1. sys_api 9679 登记（本地意图与站点现状未收敛的渠道清单——9678 是
//     操作日志分页，这是下一个空闲号）；
//  2. 菜单「配置与运维 9547 → 失联渠道 9676」播种（9676 在既有号段之后，
//     不在任何清场清单里）；
//  3. sys_role_menu 授权 admin（admin 账号在 AuthCheckRole 里豁免 Enforce）。
//
// 纯只读（无按钮位）：处置手段在渠道管理页（行级启停）与密钥管理页
// （撤下/重推）。路由层 SupplierGuard 挡供应商。无表结构变更——尺子是
// nasub_supply_key_channel 现有对账列（want/excluded/脏标志/快照）上的
// 纯查询（service.LostSourceExpr）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1881000000000NasubLostChannelsMenu)
}

const (
	nasubLostChannelsMenu  = 9676 // 失联渠道（页面）
	nasubLostChannelsApiId = 9679 // sys_api id
)

func _1881000000000NasubLostChannelsMenu(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		api := adminmodels.SysApi{
			Id: nasubLostChannelsApiId, Handle: "go-admin/app/nasub/apis.AdminSupplyKeys.Lost",
			Title: "失联渠道清单", Path: "/api/v1/nasub/admin/lost-channels", Type: "SYS", Action: "GET",
		}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}

		// ---- 2. 菜单：「配置与运维 9547 → 失联渠道 9676」（渠道管理 9593 后顺延）----
		menu := adminmodels.SysMenu{MenuId: nasubLostChannelsMenu, MenuName: "NaSubAdminLostChannels",
			Title: "失联渠道", Icon: "link", Path: "/nasub/admin/lost-channels",
			Paths:    "/0/" + strconv.Itoa(nasubAdminOpsDir) + "/" + strconv.Itoa(nasubLostChannelsMenu),
			MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/lost-channels/index",
			Sort: 80, Visible: "0", IsFrame: "1"}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", menu.MenuId, &menu); err != nil {
			return err
		}

		// ---- 3. 授权：菜单授 admin（admin 账号豁免 Enforce）----
		var admin adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
			return err // 基础种子必然建 admin 角色；缺角色说明库未初始化
		}
		if err := tx.Exec(
			"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
			admin.RoleId, menu.MenuId, admin.RoleId, menu.MenuId).Error; err != nil {
			return err
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
