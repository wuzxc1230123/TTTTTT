package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 请求日志明细表补时间二级索引 idx_nasub_request_log_time
// (created_at, log_id, pool_id)。「请求日志」页改为直接平铺明细（不再先列
// 批次再下钻）：整段保留期的「最新一页」按时间倒序取 LIMIT 行——明细是
// 最大的表，原有 (supply_id, …) 与主键 (pool_id, created_at, log_id) 两个
// 序都圈不住这种读法，没有时间索引就是全表扫描。
//
// AutoMigrate 只补缺的索引（表结构与列都不变）。MySQL 上 ADD INDEX 在线
// 执行（INPLACE，可并发读写）；表按天分区，索引是分区本地索引，倒序走
// 索引 + 分区裁剪即最新一页。幂等：AutoMigrate 天然幂等。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1803900000000NasubRequestLogTimeIndex)
}

func _1803900000000NasubRequestLogTimeIndex(db *gorm.DB, version string) error {
	// 结构变更：MySQL 的 DDL 隐式提交，不进事务（同 1803500000000）。
	if err := db.AutoMigrate(&models.RequestLog{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
