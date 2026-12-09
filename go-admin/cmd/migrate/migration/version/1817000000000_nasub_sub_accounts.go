package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 平台子账号管理上线（无建表——账号就是 sys_user，父子链接 = create_by），
// 三件事一次做全：
//
//  1. sys_api 9616-9618 登记（清单/创建/启停三个端点，9616 起此前无人占用，
//     且在 1809000000000 的 `DELETE sys_api WHERE id >= 9500` 之后，号位腾空）；
//  2. 菜单「配置与运维 9547 → 子账号管理 9564 + 按钮位 9565/9566」播种
//     （9564-9566 同在清场删除清单里，链序在其后）；
//  3. sys_role_menu 授权 admin（admin 账号在 AuthCheckRole 里豁免 Enforce）。
//
// 幂等：upsert、NOT EXISTS 授权。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1817000000000NasubSubAccounts)
}

const (
	nasubSubMenu    = 9564 // 子账号管理（页面）
	nasubSubBtnBase = 9565 // 子账号按钮位段
	nasubSubApiBase = 9616 // sys_api id 段
)

func _1817000000000NasubSubAccounts(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		apis := []adminmodels.SysApi{
			{Id: nasubSubApiBase, Handle: "go-admin/app/nasub/apis.SubAccounts.List", Title: "子账号清单", Path: "/api/v1/nasub/sub-accounts", Type: "SYS", Action: "GET"},
			{Id: nasubSubApiBase + 1, Handle: "go-admin/app/nasub/apis.SubAccounts.Create", Title: "创建子账号", Path: "/api/v1/nasub/sub-accounts", Type: "SYS", Action: "POST"},
			{Id: nasubSubApiBase + 2, Handle: "go-admin/app/nasub/apis.SubAccounts.Status", Title: "子账号启停", Path: "/api/v1/nasub/sub-accounts/:id/status", Type: "SYS", Action: "POST"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 2. 菜单：「配置与运维 9547 → 子账号管理 9564 + 按钮位」----
		var dir adminmodels.SysMenu
		if err := tx.Where("menu_id = ?", nasubAdminOpsDir).First(&dir).Error; err != nil {
			return err // 目录由 1809000000000 播种；缺行说明迁移链断裂
		}
		menu := func(m adminmodels.SysMenu) error {
			return upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", m.MenuId, &m)
		}
		page := adminmodels.SysMenu{MenuId: nasubSubMenu, MenuName: "NaSubAdminSubAccounts",
			Title: "子账号管理", Icon: "user", Path: "/nasub/admin/sub-accounts",
			Paths:    dir.Paths + "/" + strconv.Itoa(nasubSubMenu),
			MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/sub-accounts/index",
			Sort: 12, Visible: "0", IsFrame: "1"}
		if err := menu(page); err != nil {
			return err
		}
		buttons := []adminmodels.SysMenu{
			{MenuId: nasubSubBtnBase, MenuName: "NaSubSubAccountsAdd", Title: "添加", MenuType: "F", ParentId: nasubSubMenu, Permission: "nasub:subaccounts:add", Sort: 1, Visible: "0", IsFrame: "1"},
			{MenuId: nasubSubBtnBase + 1, MenuName: "NaSubSubAccountsStatus", Title: "启停", MenuType: "F", ParentId: nasubSubMenu, Permission: "nasub:subaccounts:status", Sort: 2, Visible: "0", IsFrame: "1"},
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
		menuIDs := []int{page.MenuId, buttons[0].MenuId, buttons[1].MenuId}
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
