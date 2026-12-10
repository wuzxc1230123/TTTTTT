package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 工作台「结算记录」页收窄为供应商专用——子供应商概念退役后结算只按
// 供应商出账（1847100000000 同口径），名下子账号不该再看到这本账：
//
//  1. sys_role_menu：摘掉「子供应商」（nasub_portal_sub）× 结算记录 9594
//     的授权行——工作台菜单按角色授权出树，行没了子供应商登录就看不到
//     这一页；
//  2. casbin_rule：摘掉「子供应商」× 两个结算端点（/nasub/portal/
//     settlements 与 :id/items）的 GET 策略行——工作台路由不在
//     CasbinExclude，AuthCheckRole 无策略行即拒，绕过菜单直打 API 也
//     过不去。
//
// 菜单行本身与「供应商」（nasub_portal）的授权/策略都不动。
//
// 幂等：按行删除（1847100000000 同款，DELETE 错误按既定口径不检查——
// 规则/授权表不是每个库都有，缺表的部署删个零行也不碍事）；行不在即零行。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1872000000000NasubPortalSettlementsSupplierOnly)
}

const nasubPortalSettlementsSupplierOnlyMenu = 9594 // 结算记录（工作台页面，1848000000000 播种）

var nasubPortalSettlementsSupplierOnlyPaths = []string{
	"/api/v1/nasub/portal/settlements",
	"/api/v1/nasub/portal/settlements/:id/items",
}

func _1872000000000NasubPortalSettlementsSupplierOnly(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		tx.Exec(
			"DELETE FROM sys_role_menu WHERE menu_id = ? AND role_id IN (SELECT role_id FROM sys_role WHERE role_key = ?)",
			nasubPortalSettlementsSupplierOnlyMenu, models.RoleKeyPortalSub)
		tx.Exec(
			"DELETE FROM casbin_rule WHERE ptype = 'p' AND v0 = ? AND v2 = 'GET' AND v1 IN ?",
			models.RoleKeyPortalSub, nasubPortalSettlementsSupplierOnlyPaths)
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
