package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 修改渠道密钥：PUT /nasub/channels/:id/key（与上号/启停同一道 proof）。
// 注册 sys_api 并授给 nasub_portal 工作台角色——后台走 admin 的
// sys_role_menu 固化口径（1800700000000，AuthCheckRole 豁免 Enforce），
// 归属校验在 service 的 operable 里，密钥轮换是供应商自己的日常操作。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1795420000000NasubChannelSetKey)
}

func _1795420000000NasubChannelSetKey(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(
			"INSERT INTO sys_api (id, handle, title, path, type, action, create_by, update_by) "+
				"SELECT 9519, 'go-admin/app/nasub/apis.Channels.SetChannelKey', '修改渠道密钥', '/api/v1/nasub/channels/:id/key', 'SYS', 'PUT', 0, 0 "+
				"WHERE NOT EXISTS (SELECT 1 FROM sys_api WHERE path = '/api/v1/nasub/channels/:id/key' AND action = 'PUT')").Error; err != nil {
			return err
		}
		for _, role := range []string{"nasub_portal"} {
			if err := tx.Exec(
				"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) "+
					"SELECT 'p', ?, '/api/v1/nasub/channels/:id/key', 'PUT', '', '', '' "+
					"WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1='/api/v1/nasub/channels/:id/key' AND v2='PUT')",
				role, role).Error; err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
