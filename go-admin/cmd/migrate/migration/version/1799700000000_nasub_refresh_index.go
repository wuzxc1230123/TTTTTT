package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 投放缓存表补 (pool_id, newapi_channel_id) 索引：CacheStates 每轮按这两个
// 列定位投放行更新缓存（事件驱动同步的落点），主键 (channel_id, pool_id) 的
// 前导列帮不上忙，newapi_channel_id 又没有索引——十万投放的库上每写一行都
// 是一次全表扫描。索引同时覆盖 PoolIndex 的按站点轻量扫描（channel_id 随
// 主键随行携带，无需回表）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1799700000000NasubRefreshIndex)
}

func _1799700000000NasubRefreshIndex(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 全新库:建表迁移的 AutoMigrate 已按模型标签建出同名索引,这里的
		// 1061 重复名按幂等忽略(9109 补列同款口径);存量库:AutoMigrate 不再
		// 跑,这里补建。错误不拦迁移:索引在不在,下一轮 migrate 启动时
		// AutoMigrate 的幂等比对会兜底。
		tx.Exec("CREATE INDEX idx_nasub_placement_pool_newapi ON nasub_channel_placement (pool_id, newapi_channel_id)")
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
