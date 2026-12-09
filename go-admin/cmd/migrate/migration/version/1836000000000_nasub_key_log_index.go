package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 请求日志明细换索引：idx_nasub_key_log_supply 旧定义列序是 (created_at,
// log_id, site_id)——名里带 supply 却不含 supply 列，与 idx_nasub_key_log_time
// (created_at, log_id) 前缀重复（插入密集表上白付一份写放大），密钥页查
// 询（supply_key_id IN … ORDER BY created_at DESC）一个都用不上。换成
// idx_nasub_key_log_supply_time (supply_key_id, created_at)。
//
// AutoMigrate 按名跳过已存在的索引不会重建——旧库先卸旧名再迁，让
// AutoMigrate 按模型新标签补新索引；新库 1833 起建的就是新定义，此处零
// 动作。幂等：HasIndex 守门、AutoMigrate 幂等。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1836000000000NasubKeyLogIndex)
}

func _1836000000000NasubKeyLogIndex(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.KeyRequestLog{}, &models.KeyLogCursor{}); err != nil {
		return err
	}
	if db.Migrator().HasIndex(&models.KeyRequestLog{}, "idx_nasub_key_log_supply") {
		if err := db.Migrator().DropIndex(&models.KeyRequestLog{}, "idx_nasub_key_log_supply"); err != nil {
			return err
		}
		if err := db.AutoMigrate(&models.KeyRequestLog{}); err != nil {
			return err
		}
	}
	return db.Create(&common.Migration{Version: version}).Error
}
