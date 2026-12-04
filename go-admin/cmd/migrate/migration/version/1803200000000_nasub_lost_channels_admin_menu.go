package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「失联渠道」页（9536）补授 admin 角色：1802400000000 建页时只授了
// nasub_super/nasub_admin 两角色，admin 角色按 1800700000000 起的口径
// （菜单与普通角色同源，全靠 sys_role_menu）从此页错过了——admin 登录
// 后侧栏根本不出现失联渠道。这里补上这一行授权（casbin 无需动：平台
// admin 账号在 AuthCheckRole 里豁免 Enforce）。幂等：NOT EXISTS。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1803200000000NasubLostChannelsAdminMenu)
}

func _1803200000000NasubLostChannelsAdminMenu(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var role adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&role).Error; err != nil {
			// 基础种子必然建 admin 角色；缺角色说明库未初始化，留给基础迁移
			return err
		}
		if err := tx.Exec(
			"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, 9536 WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = 9536)",
			role.RoleId, role.RoleId).Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
