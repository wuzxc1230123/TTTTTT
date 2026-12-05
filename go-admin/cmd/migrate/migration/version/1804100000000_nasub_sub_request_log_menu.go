package version

import (
	"errors"
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 与 1803700000000 建的菜单/接口同键
const (
	subRequestLogMenuID = 9615
	subRequestLogPath   = "/api/v1/nasub/portal/request-logs"
)

// 子供应商（nasub_portal_sub）补「供应商工作台 · 请求日志」：该角色建号时
// （1800100000000）从当时的 portal 全量复制菜单，而请求日志的菜单 9615 与
// 接口后来（1803700000000）只授了 nasub_portal / nasub_portal_master 两个
// 角色，子供应商的工作台从此缺这一页。本迁移只补授权——菜单进 sys_role_menu
// （工作台目录下，归属服务端写死为调用者家族，与 portal 其他页同口径），
// 明细接口 GET /nasub/portal/request-logs 进 casbin（主表接口
// /nasub/portal/request-logs/supplies 已随读侧收窄下线，不再授）。
// 幂等：NOT EXISTS；角色模板被删时授予跳过、版本行照记。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1804100000000NasubSubRequestLogMenu)
}

func _1804100000000NasubSubRequestLogMenu(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var role adminmodels.SysRole
		if err := tx.Where("role_key = ?", roleNasubPortalSub).First(&role).Error; err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			return tx.Create(&common.Migration{Version: version}).Error // 角色被删：无处可授
		}

		if err := tx.Exec(
			"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
			role.RoleId, subRequestLogMenuID, role.RoleId, subRequestLogMenuID).Error; err != nil {
			return err
		}
		if err := tx.Exec(
			"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
			roleNasubPortalSub, subRequestLogPath, "GET", roleNasubPortalSub, subRequestLogPath, "GET").Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
