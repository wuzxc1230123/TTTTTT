package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 后台「渠道管理」（配置与运维目录）上线，三件事：
//
//  1. sys_api 9653 登记（跨提交跨站点的全局渠道清单——1836 用到 9652，
//     这是下一个空闲号）；
//  2. 菜单「配置与运维 9547 → 渠道管理 9593 + 按钮位 9594」播种
//     （9593-9594 在既有号段之后，不在任何清场清单里）；
//  3. sys_role_menu 授权 admin（admin 账号在 AuthCheckRole 里豁免 Enforce）。
//
// 只读 + 渠道测试（测试端点复用密钥管理的 POST /nasub/admin/keys/channel-test，
// 不另登记）：下线/重推是密钥级操作，留在密钥管理页按提交操作。服务面
// 无可见域过滤：路由层 SupplierGuard 挡供应商。无表结构变更。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1837000000000NasubAdminChannels)
}

const (
	nasubAdminChannelsMenu    = 9593 // 渠道管理（页面）
	nasubAdminChannelsBtnBase = 9594 // 按钮位段
	nasubAdminChannelsApiBase = 9653 // sys_api id
)

func _1837000000000NasubAdminChannels(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		api := adminmodels.SysApi{
			Id: nasubAdminChannelsApiBase, Handle: "go-admin/app/nasub/apis.AdminSupplyKeys.AllChannels",
			Title: "全部渠道清单", Path: "/api/v1/nasub/admin/channels", Type: "SYS", Action: "GET",
		}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}

		// ---- 2. 菜单：「配置与运维 9547 → 渠道管理 9593 + 按钮位」----
		menu := func(m adminmodels.SysMenu) error {
			return upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", m.MenuId, &m)
		}
		page := adminmodels.SysMenu{MenuId: nasubAdminChannelsMenu, MenuName: "NaSubAdminChannels",
			Title: "渠道管理", Icon: "link", Path: "/nasub/admin/channels",
			Paths:    "/0/" + strconv.Itoa(nasubAdminOpsDir) + "/" + strconv.Itoa(nasubAdminChannelsMenu),
			MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/channels/index",
			Sort: 70, Visible: "0", IsFrame: "1"}
		if err := menu(page); err != nil {
			return err
		}
		buttons := []adminmodels.SysMenu{
			{MenuId: nasubAdminChannelsBtnBase, MenuName: "NaSubAdminChannelsTest", Title: "渠道测试",
				MenuType: "F", ParentId: nasubAdminChannelsMenu, Permission: "nasub:adminchannels:test", Sort: 1, Visible: "0", IsFrame: "1"},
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
		menuIDs := []int{page.MenuId, buttons[0].MenuId}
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
