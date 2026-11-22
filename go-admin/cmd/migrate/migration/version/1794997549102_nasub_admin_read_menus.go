package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 后台目录补齐「使用日志」菜单（共享组件双入口的后台侧，设计 §4.9/§5.2）：
// 日志的接口 1794997549100/9101 已登记授权。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549102NasubAdminReadMenus)
}

func _1794997549102NasubAdminReadMenus(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		menu := func(m adminmodels.SysMenu) error {
			return upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", m.MenuId, &m)
		}
		for _, m := range []adminmodels.SysMenu{
			{MenuId: 9519, MenuName: "NaSubAdminLogs", Title: "使用日志", Icon: "documentation",
				Path: "/nasub/admin/logs", MenuType: "C", ParentId: nasubAdminDirId,
				Component: "/nasub/admin/logs/index", Sort: 4, Visible: "0", IsFrame: "1"},
		} {
			m.Paths = "/0/9500/" + strconv.Itoa(m.MenuId)
			if err := menu(m); err != nil {
				return err
			}
		}
		roleID := func(key string) int {
			var r adminmodels.SysRole
			if err := tx.Where("role_key = ?", key).First(&r).Error; err != nil {
				return 0
			}
			return r.RoleId
		}
		for _, key := range []string{roleNasubSuper, roleNasubAdmin} {
			id := roleID(key)
			if id == 0 {
				continue
			}
			for _, menuID := range []int{9519} {
				if err := tx.Exec(
					"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
					id, menuID, id, menuID).Error; err != nil {
					return err
				}
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
