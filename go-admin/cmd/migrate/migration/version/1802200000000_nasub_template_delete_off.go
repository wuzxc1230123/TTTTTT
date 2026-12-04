package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 渠道模板删除下线：模板只增不删，不要的模板停用即可（「渠道分组」/
// 「可选模型」页同口径）。路由/处理/服务已从代码摘除，本迁移回收 1794997549104
// 播下的删除面：
//   - sys_api 9549（apis.Templates.Remove，DELETE /nasub/templates/:id）
//   - sys_menu 9525（nasub:templates:delete 按钮）及其 sys_role_menu 授权
//   - casbin_rule 的 DELETE /api/v1/nasub/templates/:id 授权（任何角色）
//
// 历史审计里的 template.delete 记录保留（审计不回删）。幂等：DELETE 天然幂等。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1802200000000NasubTemplateDeleteOff)
}

func _1802200000000NasubTemplateDeleteOff(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM sys_api WHERE id = ?", nasubApiP2Base+37).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM sys_role_menu WHERE menu_id = ?", 9525).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM sys_menu WHERE menu_id = ?", 9525).Error; err != nil {
			return err
		}
		if err := tx.Exec(
			"DELETE FROM casbin_rule WHERE ptype = 'p' AND v1 = ? AND v2 = 'DELETE'",
			"/api/v1/nasub/templates/:id").Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
