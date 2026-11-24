package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// nasub_settlement_item 加 used_quota：冻结时点的渠道合并用量计数器（与
// nasub_channel.cached_used_quota 同口径）。日志同步下线后，结算的按渠道
// 面额改走快照水位——快照单调只增，"当前读数 − 上次冻结读数"就是水位以来
// 的增量；这一列就是那个可回溯的"上次读数"，历史行按 0 起算（从未结过的
// 渠道本来就从 0 起，语义一致）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1796500000000SettlementItemUsedQuota)
}

func _1796500000000SettlementItemUsedQuota(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.SettlementItem{}); err != nil {
			return err
		}
		// 版本行必须落库，否则 /ready 的 schema 检查永远视本迁移为 pending。
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
