package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// nasub_channel_placement.cached_publication —— 远端 other_info 里
// supplier_publication 的单独留存（AutoMigrate 补列即幂等）：渠道被站点
// 删除时同步会把 state_json 清 NULL（"gone"），最后一次上架状态靠这列在
// 失联页明细继续显示。同步缓存时随 state_json 一并更新；消失时保留旧值。
// 收尾写完成记录（运行器不替迁移记，漏写即每次启动重跑）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1804700000000NasubChannelCachedPublication)
}

func _1804700000000NasubChannelCachedPublication(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.ChannelPlacement{}); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
