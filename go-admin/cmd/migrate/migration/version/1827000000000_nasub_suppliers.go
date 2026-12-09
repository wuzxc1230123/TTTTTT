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

// 供应商管理上线（「配置与运维 · 供应商管理」页），五件事一次做全：
//
//  1. nasub_portal_profile AutoMigrate 补 discount_group_id 列（AutoMigrate
//     幂等）——供应商创建时必选的折扣分组绑定落在这；
//  2. 默认角色播种：sys_role「供应商」（role_key = nasub_portal，域里的既有
//     键，1809000000000 清场随门户退场、本迁移重新拾回）——创建不再挑角色，
//     清单只查挂这个角色的账号；
//  3. sys_api 9632-9635 登记（清单/创建/编辑/启停四个端点，9632 起无人
//     占用——9626-9631 已被渠道分类与其附带登记取走）；
//  4. 菜单「配置与运维 9547 → 供应商管理 9580 + 按钮位 9581/9582/9583」播种
//     （9580-9583 同在 1809000000000 的清场删除清单里，链序在其后，号位已
//     腾空）；
//  5. sys_role_menu 授权 admin（admin 账号在 AuthCheckRole 里豁免 Enforce）；
//     「供应商」角色本身不授任何菜单——与「子供应商」角色同口径，工作菜单
//     后续用角色管理页配。
//
// 幂等：AutoMigrate、NOT EXISTS 播角色、upsert、NOT EXISTS 授权。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1827000000000NasubSuppliers)
}

const (
	nasubSuppliersMenu    = 9580 // 供应商管理（页面）
	nasubSuppliersBtnBase = 9581 // 供应商按钮位段
	nasubSuppliersApiBase = 9632 // sys_api id 段
)

func _1827000000000NasubSuppliers(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.PortalProfile{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 默认角色：供应商（键 = nasub_portal，有则不动）----
		var n int64
		if err := tx.Model(&adminmodels.SysRole{}).
			Where("role_key = ?", models.RoleKeyPortal).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			role := adminmodels.SysRole{
				RoleName: "供应商", Status: "2", RoleKey: models.RoleKeyPortal,
				RoleSort: 8, Remark: "供应商默认角色：供应商管理页创建的账号固定挂它",
			}
			if err := tx.Create(&role).Error; err != nil {
				return err
			}
		}

		// ---- 2. 接口登记 ----
		apis := []adminmodels.SysApi{
			{Id: nasubSuppliersApiBase, Handle: "go-admin/app/nasub/apis.Suppliers.List", Title: "供应商清单", Path: "/api/v1/nasub/suppliers", Type: "SYS", Action: "GET"},
			{Id: nasubSuppliersApiBase + 1, Handle: "go-admin/app/nasub/apis.Suppliers.Create", Title: "创建供应商", Path: "/api/v1/nasub/suppliers", Type: "SYS", Action: "POST"},
			{Id: nasubSuppliersApiBase + 2, Handle: "go-admin/app/nasub/apis.Suppliers.Update", Title: "编辑供应商", Path: "/api/v1/nasub/suppliers/:id", Type: "SYS", Action: "PUT"},
			{Id: nasubSuppliersApiBase + 3, Handle: "go-admin/app/nasub/apis.Suppliers.Status", Title: "供应商启停", Path: "/api/v1/nasub/suppliers/:id/status", Type: "SYS", Action: "POST"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 3. 菜单：「配置与运维 9547 → 供应商管理 9580 + 按钮位」----
		var dir adminmodels.SysMenu
		if err := tx.Where("menu_id = ?", nasubAdminOpsDir).First(&dir).Error; err != nil {
			return err // 目录由 1809000000000 播种；缺行说明迁移链断裂
		}
		page := adminmodels.SysMenu{MenuId: nasubSuppliersMenu, MenuName: "NaSubAdminSuppliers",
			Title: "供应商管理", Icon: "peoples", Path: "/nasub/admin/suppliers",
			Paths:    dir.Paths + "/" + strconv.Itoa(nasubSuppliersMenu),
			MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/suppliers/index",
			Sort: 14, Visible: "0", IsFrame: "1"}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}
		buttons := []adminmodels.SysMenu{
			{MenuId: nasubSuppliersBtnBase, MenuName: "NaSubSuppliersAdd", Title: "添加", MenuType: "F", ParentId: nasubSuppliersMenu, Permission: "nasub:suppliers:add", Sort: 1, Visible: "0", IsFrame: "1"},
			{MenuId: nasubSuppliersBtnBase + 1, MenuName: "NaSubSuppliersStatus", Title: "启停", MenuType: "F", ParentId: nasubSuppliersMenu, Permission: "nasub:suppliers:status", Sort: 2, Visible: "0", IsFrame: "1"},
			{MenuId: nasubSuppliersBtnBase + 2, MenuName: "NaSubSuppliersEdit", Title: "编辑", MenuType: "F", ParentId: nasubSuppliersMenu, Permission: "nasub:suppliers:edit", Sort: 3, Visible: "0", IsFrame: "1"},
		}
		for i := range buttons {
			buttons[i].Paths = page.Paths + "/" + strconv.Itoa(buttons[i].MenuId)
			if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", buttons[i].MenuId, &buttons[i]); err != nil {
				return err
			}
		}

		// ---- 4. 授权：菜单与按钮位授 admin（admin 账号豁免 Enforce）----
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
