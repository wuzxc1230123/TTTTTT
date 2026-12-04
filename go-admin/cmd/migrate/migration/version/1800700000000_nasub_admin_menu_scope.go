package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// admin 的左侧菜单自此与普通角色同源（sys_role_menu 配置），不再走
// 「role_key=admin 返回全量菜单」的代码旁路——此前该旁路让 admin 永远
// 看得到供应商工作台（/portal 子树）这类供应商侧入口，无法用角色配置
// 收口。本迁移把 admin 现有的可见面固化为授权：系统管理 + 供货管理全部
// （含 visible=1 隐藏的 9522，显隐仍由 visible 控制），唯独不含供应商
// 工作台 9600 子树；此后增减 admin 的菜单在「角色管理」里配。
//
// 幂等：授权 NOT EXISTS，可重复执行。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1800700000000NasubAdminMenuScope)
}

func _1800700000000NasubAdminMenuScope(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var role adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&role).Error; err != nil {
			// 基础种子必然建 admin 角色；缺角色说明库未初始化，留给基础迁移
			return err
		}

		// 全部 M/C 菜单，除 9600 及其子树（paths 形如 /0/9600/9601）。
		// paths 为 NULL 的行视为不在工作台子树内（当前 M/C 均有值，防御未来数据）。
		if err := tx.Exec(
			"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, menu_id FROM sys_menu "+
				"WHERE menu_type IN ('M','C') AND menu_id != 9600 "+
				"AND (paths IS NULL OR paths NOT LIKE '/0/9600/%') "+
				"AND NOT EXISTS (SELECT 1 FROM sys_role_menu rm WHERE rm.role_id = ? AND rm.menu_id = sys_menu.menu_id)",
			role.RoleId, role.RoleId).Error; err != nil {
			return err
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
