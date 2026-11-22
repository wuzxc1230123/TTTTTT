package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 拆除按 Key 测试/查余额模块（key 库）：删 key_balance 表、号池 key_dsn 列、
// key_probe 设置行、keys 路由的 sys_api/casbin/菜单关联。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549108NasubDropKeyProbe)
}

func _1794997549108NasubDropKeyProbe(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 表
		tx.Exec("DROP TABLE IF EXISTS nasub_channel_key_balance")
		// 列
		tx.Exec("ALTER TABLE nasub_pool DROP COLUMN key_dsn")
		// 设置行
		tx.Exec("DELETE FROM nasub_setting WHERE `key` = 'key_probe'")
		// 路由种子 + casbin + 菜单关联（105 号迁移种的 keys 5 条）
		keyPaths := []string{
			"/api/v1/nasub/channels/:id/keys",
			"/api/v1/nasub/channels/:id/keys/enable",
			"/api/v1/nasub/channels/:id/keys/disable",
			"/api/v1/nasub/channels/:id/keys/test",
			"/api/v1/nasub/channels/:id/keys/balance",
		}
		for _, path := range keyPaths {
			tx.Exec("DELETE FROM sys_api WHERE path = ?", path)
			tx.Exec("DELETE FROM casbin_rule WHERE v1 = ?", path)
		}
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_api_id NOT IN (SELECT id FROM sys_api)")
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
