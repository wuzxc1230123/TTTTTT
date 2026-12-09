package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「系统管理」菜单归位与收敛，三件事（全部幂等，可重放）：
//
//  1. 用户管理 3 与角色管理 52 挂回「系统管理 2」：早前某轮菜单重组把它们
//     挂到了门户目录 9500 下，1809000000000 清场删掉 9500 后两条成了孤儿
//     （父级不存在即永不渲染），admin 的 sys_role_menu 授权一直在——这里只
//     修挂载与 paths，不改 title/权限。
//  2. 参数设置 540 隐藏（visible='1'）：登录与 casbin 链必要的配置接口全部
//     保留，只是不再在侧边栏露出。
//
// 只动 parent_id/paths/sort/visible 这些键控无关列，menu-seed 黄金清单不受
// 影响（menu_seed_manifest_test 对键控无关 UPDATE 放行）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1811000000000AdminMenusRegroup)
}

func _1811000000000AdminMenusRegroup(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 用户管理：孤儿父级 9500 → 系统管理 2；sort 3 让它排在该目录首位
		// （接口管理 10 / 角色管理 4 / 菜单管理 30 之前）。
		tx.Exec("UPDATE sys_menu SET parent_id = 2, paths = '/0/2/3', sort = 3 WHERE menu_id = 3 AND parent_id <> 2")
		// 角色管理：同轮孤儿，一并归位（排用户管理之后、接口管理之前）。
		tx.Exec("UPDATE sys_menu SET parent_id = 2, paths = '/0/2/52', sort = 4 WHERE menu_id = 52 AND parent_id <> 2")
		// 参数设置：隐藏不删——页面与接口仍在，只是不再露出。
		tx.Exec("UPDATE sys_menu SET visible = '1' WHERE menu_id = 540 AND visible <> '1'")
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
