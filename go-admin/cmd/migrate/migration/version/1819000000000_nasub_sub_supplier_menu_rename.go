package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 子供应商改名落到底：组件名、菜单名、路径、权限键与接口路径全部跟着走。
// 此前两程（1817000000000 建面、1818000000000 换口径）落的都是「子账号」
// 的键控；menu_name 是 i18n 的键、一律不许原地改，按既定口径删旧建新：
//
//  1. 旧面四行退场：页面 9564 + 按钮位 9565/9566/9567（规则子行、授权先行）；
//  2. 新面四行上位：页面 9568（NaSubAdminSubSuppliers，/nasub/admin/
//     sub-suppliers，9568 起同在 1809000000000 的清场删除清单里）+ 按钮位
//     9569-9571（nasub:subsuppliers:add/status/edit），admin 授权跟上；
//  3. sys_api 9616-9619 换 handle（apis.SubSuppliers.*）与路径
//     （/api/v1/nasub/sub-suppliers），id 与标题不动。
//
// 幂等：删除按行、upsert、NOT EXISTS 授权。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1819000000000NasubSubSupplierMenuRename)
}

const (
	nasubSupplierMenu    = 9568 // 子供应商管理（页面）
	nasubSupplierBtnBase = 9569 // 子供应商按钮位段
)

// nasubSubAccountMenuIds 旧「子账号」面的四行：改名的删旧建新口径里整段退场。
var nasubSubAccountMenuIds = []int{9564, 9565, 9566, 9567}

func _1819000000000NasubSubSupplierMenuRename(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 旧面退场：规则子行与授权先行，菜单行随后 ----
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_menu_menu_id IN (?)", nasubSubAccountMenuIds)
		tx.Exec("DELETE FROM sys_role_menu WHERE menu_id IN (?)", nasubSubAccountMenuIds)
		tx.Exec("DELETE FROM sys_menu WHERE menu_id IN (?)", nasubSubAccountMenuIds)

		// ---- 2. 新面：页面挂在配置与运维 9547 下，按钮位三枚 ----
		var dir adminmodels.SysMenu
		if err := tx.Where("menu_id = ?", nasubAdminOpsDir).First(&dir).Error; err != nil {
			return err // 目录由 1809000000000 播种；缺行说明迁移链断裂
		}
		page := adminmodels.SysMenu{MenuId: nasubSupplierMenu, MenuName: "NaSubAdminSubSuppliers",
			Title: "子供应商管理", Icon: "user", Path: "/nasub/admin/sub-suppliers",
			Paths:    dir.Paths + "/" + strconv.Itoa(nasubSupplierMenu),
			MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/sub-suppliers/index",
			Sort: 12, Visible: "0", IsFrame: "1"}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}
		buttons := []adminmodels.SysMenu{
			{MenuId: nasubSupplierBtnBase, MenuName: "NaSubSubSuppliersAdd", Title: "添加", MenuType: "F", ParentId: nasubSupplierMenu, Permission: "nasub:subsuppliers:add", Sort: 1, Visible: "0", IsFrame: "1"},
			{MenuId: nasubSupplierBtnBase + 1, MenuName: "NaSubSubSuppliersStatus", Title: "启停", MenuType: "F", ParentId: nasubSupplierMenu, Permission: "nasub:subsuppliers:status", Sort: 2, Visible: "0", IsFrame: "1"},
			{MenuId: nasubSupplierBtnBase + 2, MenuName: "NaSubSubSuppliersEdit", Title: "编辑", MenuType: "F", ParentId: nasubSupplierMenu, Permission: "nasub:subsuppliers:edit", Sort: 3, Visible: "0", IsFrame: "1"},
		}
		for i := range buttons {
			buttons[i].Paths = page.Paths + "/" + strconv.Itoa(buttons[i].MenuId)
			if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", buttons[i].MenuId, &buttons[i]); err != nil {
				return err
			}
		}

		// ---- 3. sys_api：换 handle 与路径，id 与标题不动 ----
		apis := []adminmodels.SysApi{
			{Id: nasubSubApiBase, Handle: "go-admin/app/nasub/apis.SubSuppliers.List", Title: "子供应商清单", Path: "/api/v1/nasub/sub-suppliers", Type: "SYS", Action: "GET"},
			{Id: nasubSubApiBase + 1, Handle: "go-admin/app/nasub/apis.SubSuppliers.Create", Title: "创建子供应商", Path: "/api/v1/nasub/sub-suppliers", Type: "SYS", Action: "POST"},
			{Id: nasubSubApiBase + 2, Handle: "go-admin/app/nasub/apis.SubSuppliers.Status", Title: "子供应商启停", Path: "/api/v1/nasub/sub-suppliers/:id/status", Type: "SYS", Action: "POST"},
			{Id: nasubSubEditApi, Handle: "go-admin/app/nasub/apis.SubSuppliers.Update", Title: "编辑子供应商", Path: "/api/v1/nasub/sub-suppliers/:id", Type: "SYS", Action: "PUT"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 4. 授权：新面四行授 admin（admin 账号豁免 Enforce）----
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
