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

// 站点推送规则上线，四件事一次做全：
//
//  1. nasub_site_push_rule 建表 + nasub_site 补两列（groups_json /
//     groups_fetched_at，上游分组缓存——AutoMigrate 对存量表自动加列，幂等）；
//  2. sys_api 9604-9607 登记（规则清单/批量保存/规则启停/分组四个端点，
//     9604 起此前无人占用）；
//  3. 菜单「站点管理 9546」下加按钮位 9558「推送规则」（nasub:sites:rule，
//     9558 在 1809000000000 清场删除清单里，号位已腾空）；
//  4. sys_role_menu 授权 admin（admin 账号在 AuthCheckRole 里豁免 Enforce）。
//
// 幂等：AutoMigrate、upsert、NOT EXISTS 授权。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1813000000000NasubSitePushRules)
}

const (
	nasubSiteRuleBtn   = 9558 // 推送规则按钮位
	nasubSiteRuleApiBd = 9604 // sys_api id 段
)

func _1813000000000NasubSitePushRules(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.SitePushRule{}, &models.Site{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		apis := []adminmodels.SysApi{
			{Id: nasubSiteRuleApiBd, Handle: "go-admin/app/nasub/apis.Sites.ListRules", Title: "站点推送规则清单", Path: "/api/v1/nasub/sites/:id/push-rules", Type: "SYS", Action: "GET"},
			{Id: nasubSiteRuleApiBd + 1, Handle: "go-admin/app/nasub/apis.Sites.SaveRules", Title: "保存站点推送规则", Path: "/api/v1/nasub/sites/:id/push-rules", Type: "SYS", Action: "PUT"},
			{Id: nasubSiteRuleApiBd + 2, Handle: "go-admin/app/nasub/apis.Sites.RuleStatus", Title: "推送规则启停", Path: "/api/v1/nasub/sites/:id/push-rules/:rid/status", Type: "SYS", Action: "POST"},
			{Id: nasubSiteRuleApiBd + 3, Handle: "go-admin/app/nasub/apis.Sites.Groups", Title: "站点上游分组", Path: "/api/v1/nasub/sites/:id/groups", Type: "SYS", Action: "GET"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 2. 按钮：「站点管理 9546 → 推送规则 9558」----
		var page adminmodels.SysMenu
		if err := tx.Where("menu_id = ?", nasubSiteMenu).First(&page).Error; err != nil {
			return err // 页面菜单由 1811500000000 播种；缺行说明迁移链断裂
		}
		button := adminmodels.SysMenu{MenuId: nasubSiteRuleBtn, MenuName: "NaSubSitesRule",
			Title: "推送规则", MenuType: "F", ParentId: nasubSiteMenu,
			Permission: "nasub:sites:rule", Sort: 5, Visible: "0", IsFrame: "1",
			Paths: page.Paths + "/" + strconv.Itoa(nasubSiteRuleBtn)}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", button.MenuId, &button); err != nil {
			return err
		}

		// ---- 3. 授权：按钮位授 admin（admin 账号豁免 Enforce）----
		var admin adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
			return err // 基础种子必然建 admin 角色；缺角色说明库未初始化
		}
		if err := tx.Exec(
			"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
			admin.RoleId, button.MenuId, admin.RoleId, button.MenuId).Error; err != nil {
			return err
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
