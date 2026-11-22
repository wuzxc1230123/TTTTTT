package version

import (
	"fmt"
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 建出 nasub 模块的全部表（设计文档 §4.2），并把渠道本地 id 的起点设为
// 10000：本地 id 与号池里 new-api 自己的渠道 id 绝不能混淆，这是整个
// 幂等与对账机制的红线。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549096NasubTables)
}

func _1794997549096NasubTables(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(
			&models.Channel{}, &models.ChannelPlacement{},
			&models.Template{},
			&models.Pool{}, &models.PoolSync{}, &models.SyncConflict{},
			&models.PortalProfile{}, &models.Settlement{}, &models.ApiToken{},
			&models.AuditLog{},
		); err != nil {
			return err
		}

		// ---- 本地渠道 id 从 10000 起 ----
		// MySQL 用 AUTO_INCREMENT；PostgreSQL 用序列（gorm AutoMigrate 的默认
		// 命名 <table>_<column>_seq）。SQLite 无序列，它的 rowid 从空表起就是
		// 1，但 sqlite 只用于本地测试，不承载"不能与号池 id 混淆"的生产语义。
		switch tx.Dialector.Name() {
		case "mysql":
			if err := tx.Exec("ALTER TABLE nasub_channel AUTO_INCREMENT = 10000").Error; err != nil {
				return fmt.Errorf("set nasub_channel auto_increment: %w", err)
			}
		case "postgres":
			if err := tx.Exec(`SELECT setval(pg_get_serial_sequence('nasub_channel', 'id'), 10000, false)`).Error; err != nil {
				return fmt.Errorf("set nasub_channel id sequence: %w", err)
			}
		}

		// ---- 审计 ip 前缀搜索索引 ----
		// 列 tag 表达不了"MySQL 前缀索引 / PostgreSQL text_pattern_ops"这个
		// 组合，两方言各建各的；HasIndex 让重跑不炸。
		if !tx.Migrator().HasIndex(&models.AuditLog{}, "idx_nasub_audit_ip") {
			switch tx.Dialector.Name() {
			case "mysql":
				if err := tx.Exec("CREATE INDEX idx_nasub_audit_ip ON nasub_audit_log (ip(16))").Error; err != nil {
					return fmt.Errorf("create nasub audit ip index: %w", err)
				}
			case "postgres":
				if err := tx.Exec("CREATE INDEX idx_nasub_audit_ip ON nasub_audit_log (ip text_pattern_ops)").Error; err != nil {
					return fmt.Errorf("create nasub audit ip index: %w", err)
				}
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
