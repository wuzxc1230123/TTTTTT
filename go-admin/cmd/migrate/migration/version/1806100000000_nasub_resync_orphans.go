package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 复刻台账的孤儿列（orphans TEXT + orphan_count）：resync 清点出的站点孤儿
// （远端有、本地无归属）此前只拼进 512 字符的 error 列——孤儿一多写入即
// 溢出（MySQL 严格模式直接报错，且调用点吞错，任务行卡 running）。明细改
// 走独立 TEXT 列，error 只留短摘要。旧行经 ADD COLUMN 默认空，行为不变。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1806100000000NasubResyncOrphans)
}

func _1806100000000NasubResyncOrphans(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.ResyncJob{}); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
