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

// 折扣分组上线（「配置与运维 · 折扣分组」页），四件事一次做全：
//
//  1. nasub_discount_group / nasub_discount_group_item 建表（AutoMigrate
//     幂等）——命名的逐模型折扣目录，组下每 (渠道类型, 模型) 至多一项；
//  2. sys_api 9620-9625 登记（清单/新建/改名/启停/明细读/明细整批保存
//     六个端点，9620-9625 同在 1809000000000 的清场删除清单里）；
//  3. 菜单「配置与运维 9547 → 折扣分组 9572 + 按钮位 9573/9574/9575」播种
//     （9572-9575 在清场迁移的删除清单里，链序在其后，号位已腾空）；
//  4. sys_role_menu 授权 admin（admin 账号在 AuthCheckRole 里豁免 Enforce）。
//
// 幂等：AutoMigrate、upsert、NOT EXISTS 授权。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1820000000000NasubDiscountGroups)
}

const (
	nasubDiscountGroupMenu    = 9572 // 折扣分组（页面）
	nasubDiscountGroupBtnBase = 9573 // 折扣分组按钮位段
	nasubDiscountGroupApiBase = 9620 // sys_api id 段
)

func _1820000000000NasubDiscountGroups(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.DiscountGroup{}, &models.DiscountGroupItem{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		apis := []adminmodels.SysApi{
			{Id: nasubDiscountGroupApiBase, Handle: "go-admin/app/nasub/apis.DiscountGroups.List", Title: "折扣分组清单", Path: "/api/v1/nasub/discount-groups", Type: "SYS", Action: "GET"},
			{Id: nasubDiscountGroupApiBase + 1, Handle: "go-admin/app/nasub/apis.DiscountGroups.Create", Title: "新建折扣分组", Path: "/api/v1/nasub/discount-groups", Type: "SYS", Action: "POST"},
			{Id: nasubDiscountGroupApiBase + 2, Handle: "go-admin/app/nasub/apis.DiscountGroups.Update", Title: "修改折扣分组", Path: "/api/v1/nasub/discount-groups/:id", Type: "SYS", Action: "PUT"},
			{Id: nasubDiscountGroupApiBase + 3, Handle: "go-admin/app/nasub/apis.DiscountGroups.Status", Title: "折扣分组启停", Path: "/api/v1/nasub/discount-groups/:id/status", Type: "SYS", Action: "POST"},
			{Id: nasubDiscountGroupApiBase + 4, Handle: "go-admin/app/nasub/apis.DiscountGroups.Details", Title: "折扣分组明细", Path: "/api/v1/nasub/discount-groups/:id/details", Type: "SYS", Action: "GET"},
			{Id: nasubDiscountGroupApiBase + 5, Handle: "go-admin/app/nasub/apis.DiscountGroups.SaveDetails", Title: "保存折扣分组明细", Path: "/api/v1/nasub/discount-groups/:id/details", Type: "SYS", Action: "PUT"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 2. 菜单：「配置与运维 9547 → 折扣分组 9572 + 按钮位」----
		var dir adminmodels.SysMenu
		if err := tx.Where("menu_id = ?", nasubAdminOpsDir).First(&dir).Error; err != nil {
			return err // 目录由 1809000000000 播种；缺行说明迁移链断裂
		}
		page := adminmodels.SysMenu{MenuId: nasubDiscountGroupMenu, MenuName: "NaSubAdminDiscountGroups",
			Title: "折扣分组", Icon: "rate", Path: "/nasub/admin/discount-groups",
			Paths:    dir.Paths + "/" + strconv.Itoa(nasubDiscountGroupMenu),
			MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/discount-groups/index",
			Sort: 13, Visible: "0", IsFrame: "1"}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}
		buttons := []adminmodels.SysMenu{
			{MenuId: nasubDiscountGroupBtnBase, MenuName: "NaSubDiscountGroupsAdd", Title: "添加", MenuType: "F", ParentId: nasubDiscountGroupMenu, Permission: "nasub:discountgroups:add", Sort: 1, Visible: "0", IsFrame: "1"},
			{MenuId: nasubDiscountGroupBtnBase + 1, MenuName: "NaSubDiscountGroupsStatus", Title: "启停", MenuType: "F", ParentId: nasubDiscountGroupMenu, Permission: "nasub:discountgroups:status", Sort: 2, Visible: "0", IsFrame: "1"},
			{MenuId: nasubDiscountGroupBtnBase + 2, MenuName: "NaSubDiscountGroupsEdit", Title: "编辑", MenuType: "F", ParentId: nasubDiscountGroupMenu, Permission: "nasub:discountgroups:edit", Sort: 3, Visible: "0", IsFrame: "1"},
		}
		for i := range buttons {
			buttons[i].Paths = page.Paths + "/" + strconv.Itoa(buttons[i].MenuId)
			if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", buttons[i].MenuId, &buttons[i]); err != nil {
				return err
			}
		}

		// ---- 3. 授权：菜单与按钮位授 admin（admin 账号豁免 Enforce）----
		var admin adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
			return err // 基础种子必然建 admin 角色；缺角色说明库未初始化
		}
		for _, id := range []int{page.MenuId, buttons[0].MenuId, buttons[1].MenuId, buttons[2].MenuId} {
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				admin.RoleId, id, admin.RoleId, id).Error; err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
