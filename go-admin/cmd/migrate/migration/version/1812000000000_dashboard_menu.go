package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 控制台菜单恢复：路由端 /dashboard 一直是静态固定路由（登录落点 + 固定
// 标签），但侧边栏入口依赖 sys_menu 的同名行——早前它挂在「总览与账户」
// 目录下，1809000000000 清场把该目录连同菜单行一起删了，侧边栏从此没有
// 控制台入口。本迁移把这条线补回来（幂等 upsert）：
//
//   - 目录「总览与账户 9500」（sort 1，排侧边栏首位）；
//   - 页面「控制台 9501」→ /dashboard/index（menu_name=Dashboard 与静态
//     路由同名：keep-alive 的 include 按路由名匹配组件名）；
//   - sys_role_menu 授 admin。
//
// 9500/9501 在清场迁移的删除清单里，链序在其后，号位已腾空。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1812000000000DashboardMenu)
}

const (
	overviewDir   = 9500 // 总览与账户目录
	dashboardMenu = 9501 // 控制台页面
)

func _1812000000000DashboardMenu(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		menu := func(m adminmodels.SysMenu) error {
			return upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", m.MenuId, &m)
		}
		dir := adminmodels.SysMenu{MenuId: overviewDir, MenuName: "OverviewDir",
			Title: "总览与账户", Icon: "dashboard", Path: "/overview", Paths: "/0/" + strconv.Itoa(overviewDir),
			MenuType: "M", ParentId: 0, Component: "Layout", Sort: 1, Visible: "0", IsFrame: "1"}
		if err := menu(dir); err != nil {
			return err
		}
		page := adminmodels.SysMenu{MenuId: dashboardMenu, MenuName: "Dashboard",
			Title: "控制台", Icon: "dashboard", Path: "/dashboard",
			Paths:    dir.Paths + "/" + strconv.Itoa(dashboardMenu),
			MenuType: "C", ParentId: overviewDir, Component: "/dashboard/index",
			Sort: 1, Visible: "0", IsFrame: "1"}
		if err := menu(page); err != nil {
			return err
		}

		// 授权 admin（admin 账号豁免 Enforce，菜单可见性走 role_menu）
		var admin adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
			return err // 基础种子必然建 admin 角色；缺角色说明库未初始化
		}
		for _, id := range []int{overviewDir, dashboardMenu} {
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				admin.RoleId, id, admin.RoleId, id).Error; err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
