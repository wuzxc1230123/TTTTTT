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

// 站点管理（待对接的 New API 站点登记簿）上线，四件事一次做全：
//
//  1. nasub_site 建表（AutoMigrate 幂等）——旧站点体系（nasub_pool 等）
//     已随 1809000000000 清场 DROP，本表是新起点，数据从零开始；
//  2. sys_api 9599-9603 登记（清单/新建/修改/启停/测试五个端点，均在
//     清场迁移的 `DELETE sys_api WHERE id >= 9500` 之后，号位已腾空）；
//  3. 菜单「配置与运维 9547 → 站点管理 9546 + 按钮位 9554-9557」播种
//     （9546/9554-9557 同在清场迁移的删除清单里，链序在其后）；
//  4. sys_role_menu 授权 admin（admin 账号在 AuthCheckRole 里豁免 Enforce）。
//
// 幂等：AutoMigrate、upsert、NOT EXISTS 授权。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1811500000000NasubSites)
}

const (
	nasubSiteMenu    = 9546 // 站点管理（页面）
	nasubSiteBtnBase = 9554 // 站点按钮位段
	nasubSiteApiBase = 9599 // sys_api id 段
)

func _1811500000000NasubSites(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.Site{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		apis := []adminmodels.SysApi{
			{Id: nasubSiteApiBase, Handle: "go-admin/app/nasub/apis.Sites.List", Title: "站点清单", Path: "/api/v1/nasub/sites", Type: "SYS", Action: "GET"},
			{Id: nasubSiteApiBase + 1, Handle: "go-admin/app/nasub/apis.Sites.Create", Title: "新建站点", Path: "/api/v1/nasub/sites", Type: "SYS", Action: "POST"},
			{Id: nasubSiteApiBase + 2, Handle: "go-admin/app/nasub/apis.Sites.Update", Title: "修改站点", Path: "/api/v1/nasub/sites/:id", Type: "SYS", Action: "PUT"},
			{Id: nasubSiteApiBase + 3, Handle: "go-admin/app/nasub/apis.Sites.Status", Title: "站点启停", Path: "/api/v1/nasub/sites/:id/status", Type: "SYS", Action: "POST"},
			{Id: nasubSiteApiBase + 4, Handle: "go-admin/app/nasub/apis.Sites.Test", Title: "测试站点连接", Path: "/api/v1/nasub/sites/:id/test", Type: "SYS", Action: "POST"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 2. 菜单：「配置与运维 9547 → 站点管理 9546 + 按钮位」----
		menu := func(m adminmodels.SysMenu) error {
			return upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", m.MenuId, &m)
		}
		page := adminmodels.SysMenu{MenuId: nasubSiteMenu, MenuName: "NaSubAdminSites",
			Title: "站点管理", Icon: "server", Path: "/nasub/admin/sites",
			Paths:    "/0/" + strconv.Itoa(nasubAdminOpsDir) + "/" + strconv.Itoa(nasubSiteMenu),
			MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/sites/index",
			Sort: 10, Visible: "0", IsFrame: "1"}
		if err := menu(page); err != nil {
			return err
		}
		buttons := []adminmodels.SysMenu{
			{MenuId: nasubSiteBtnBase, MenuName: "NaSubSitesAdd", Title: "添加", MenuType: "F", ParentId: nasubSiteMenu, Permission: "nasub:sites:add", Sort: 1, Visible: "0", IsFrame: "1"},
			{MenuId: nasubSiteBtnBase + 1, MenuName: "NaSubSitesEdit", Title: "编辑", MenuType: "F", ParentId: nasubSiteMenu, Permission: "nasub:sites:edit", Sort: 2, Visible: "0", IsFrame: "1"},
			{MenuId: nasubSiteBtnBase + 2, MenuName: "NaSubSitesStatus", Title: "启停", MenuType: "F", ParentId: nasubSiteMenu, Permission: "nasub:sites:status", Sort: 3, Visible: "0", IsFrame: "1"},
			{MenuId: nasubSiteBtnBase + 3, MenuName: "NaSubSitesTest", Title: "测试连接", MenuType: "F", ParentId: nasubSiteMenu, Permission: "nasub:sites:test", Sort: 4, Visible: "0", IsFrame: "1"},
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
		menuIDs := []int{page.MenuId, buttons[0].MenuId, buttons[1].MenuId, buttons[2].MenuId, buttons[3].MenuId}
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
