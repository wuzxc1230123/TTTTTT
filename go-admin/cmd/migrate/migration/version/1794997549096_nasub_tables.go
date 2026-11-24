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
// 10000：本地 id 与站点里 new-api 自己的渠道 id 绝不能混淆，这是整个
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
			&models.Pool{},
			&models.PortalProfile{}, &models.Settlement{}, &models.ApiToken{},
			&models.AuditLog{},
		); err != nil {
			return err
		}

		// ---- 本地渠道 id 从 10000 起 ----
		// MySQL 用 AUTO_INCREMENT；PostgreSQL 用序列（gorm AutoMigrate 的默认
		// 命名 <table>_<column>_seq）。SQLite 无序列，它的 rowid 从空表起就是
		// 1，但 sqlite 只用于本地测试，不承载"不能与站点 id 混淆"的生产语义。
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

		// ---- 审计 ip 前缀索引已随 ip 列下线 ----
		// 审计简化（模型不再带 ip/forwarded_for/user_agent）后，全新库里
		// AutoMigrate 建出的 nasub_audit_log 没有这些列，这里若再按列建
		// 索引会令全新安装失败；存量库的列与索引由 1796300000000 拆除。

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
