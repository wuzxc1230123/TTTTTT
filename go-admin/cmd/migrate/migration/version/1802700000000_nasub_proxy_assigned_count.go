package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 代理池的分配计数列（assigned_count）：提交留空代理时按「最少分配优先」
// 从池里挑一台并原子 +1——全局负载均衡的保证（每次分配各代理计数差 ≤1，
// 与提交是否并发无关）。alivePoolProxies 的洗牌只保证批内均匀，跨提交是
// 概率均匀，这里升级为确定性轮转。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1802700000000NasubProxyAssignedCount)
}

func _1802700000000NasubProxyAssignedCount(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.ProxyPoolItem{}); err != nil {
			return err
		}
		// AutoMigrate 落的列可空：存量 NULL 会让「最少分配优先」永远命中
		// 同一行（NULL 排最前且 +1 后仍是 NULL），回填 0 才有轮转语义。
		if err := tx.Exec("UPDATE nasub_proxy_pool SET assigned_count = 0 WHERE assigned_count IS NULL").Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
