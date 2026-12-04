package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// admin 可见面重同步：1800700000000 把 admin 的左侧菜单固化为 sys_role_menu
// 授权并停掉「role_key=admin 返回全量菜单」旁路，此后新增的后台菜单
// （1800900000000 上号 9534、1801100000000 代理池 9536、1801200000000
// 折扣模板 9538）都刻意不授 admin——生产老库在「角色管理」里手工配。
// 全新空库没有这一步手工配置，admin 只看得到 1800700000000 时点的固化面，
// 之后的所有后台页面全部不可见。本迁移把同一条固化规则重放到当前时点：
// 全部 M/C 菜单、仍排除供应商工作台 9600 子树、NOT EXISTS 幂等——
// 不回删任何手工收窄的授权，只补齐缺的后台页。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1801300000000NasubAdminMenuResync)
}

func _1801300000000NasubAdminMenuResync(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var role adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&role).Error; err != nil {
			// 基础种子必然建 admin 角色；缺角色说明库未初始化，留给基础迁移
			return err
		}

		// 与 1800700000000 同一谓词：M/C 全量，除 9600 及其子树
		// （paths 形如 /0/9600/9601）；paths 为 NULL 视为不在工作台子树内。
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
