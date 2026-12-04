package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 修复 nasub_bill_check 索引与唯一约束：
// 1. 旧结构同时把 id 和 channel_id 标成 primaryKey（复合主键），并发登记会插重；
//    去重后加 channel_id 唯一索引 uk_nasub_bill_check_channel。
// 2. 增加 (pool_id, done, due_at) 联合索引，按站点隔离查询到期核对行，避免慢查和跨站点饿死。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1800200000000NasubBillCheckFix)
}

func _1800200000000NasubBillCheckFix(db *gorm.DB, version string) error {
	// 清理历史可能因并发插入的同 channel_id 重复行（保留最新一条）
	_ = db.Exec(`DELETE a FROM nasub_bill_check a
		JOIN nasub_bill_check b ON a.channel_id = b.channel_id AND a.id < b.id`).Error
	// 幂等创建唯一索引和联合索引（全新库 AutoMigrate 已建时忽略 1061 重复键错误）
	_ = db.Exec(`CREATE UNIQUE INDEX uk_nasub_bill_check_channel ON nasub_bill_check (channel_id)`).Error
	_ = db.Exec(`CREATE INDEX idx_nasub_bill_check_pool_due ON nasub_bill_check (pool_id, done, due_at)`).Error
	return db.Create(&common.Migration{Version: version}).Error
}
