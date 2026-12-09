package version

import (
	"fmt"
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 供应商与子供应商补控制台菜单授权，1838000000000 的下半场：
//
// 控制台（/dashboard）是登录落点，board.go 说「管理员与工作台账号都看」；
// 1838000000000 把 GET /api/v1/nasub/board 与 GET /api/v1/nasub/broadcasts/
// active 的 casbin 策略行补给了两个工作台角色，接口侧 403「对不起，您没
// 有该接口访问权限」就此打住；但侧边栏入口走的是另一张表——1812000000000
// 播的「总览与账户 9500 → 控制台 9501」当时只授了 admin（sys_role_menu），
// 供应商登录后 menurole 里没有这两行：页落点 /dashboard 能进（静态路由），
// 侧边栏却只有一个「渠道」，控制台进去了就回不来。
//
// 这里给 供应商（nasub_portal）与 子供应商（nasub_portal_sub）补 9500/9501
// 两行 sys_role_menu。菜单行本身不动（1812000000000 的产物），只补授权——
// 与 casbin 侧同口径：接口行 1838000000000 已授，这里授的是看见的把手。
//
// 幂等：NOT EXISTS 播授权；角色未播种（迁移链未跑全）时零行通过，角色管理
// 页可后补。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1840000000000NasubPortalConsoleMenu)
}

// nasubPortalConsoleMenus 是控制台入口的两行菜单：目录与页面，成对授予，
// 只授页面不授目录会让它在侧边栏里没有挂靠。
var nasubPortalConsoleMenus = []int{9500, 9501}

func _1840000000000NasubPortalConsoleMenu(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 菜单行由 1812000000000 播种；缺行说明迁移链断裂，授权行播下去
		// 也是孤儿。
		var menuCount int64
		if err := tx.Model(&adminmodels.SysMenu{}).
			Where("menu_id IN ?", nasubPortalConsoleMenus).Count(&menuCount).Error; err != nil {
			return err
		}
		if menuCount != int64(len(nasubPortalConsoleMenus)) {
			return fmt.Errorf("nasub portal console menu: want %d console menu rows (9500/9501, seeded by 1812000000000), have %d", len(nasubPortalConsoleMenus), menuCount)
		}

		var roles []adminmodels.SysRole
		if err := tx.Where("role_key IN ?", []string{models.RoleKeyPortal, models.RoleKeyPortalSub}).
			Find(&roles).Error; err != nil {
			return err
		}
		for _, role := range roles {
			for _, menuId := range nasubPortalConsoleMenus {
				if err := tx.Exec(
					"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
					role.RoleId, menuId, role.RoleId, menuId).Error; err != nil {
					return err
				}
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
