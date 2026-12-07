package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// nasub_channel_placement.state_hash —— 同步缓存的 diff 落库（AutoMigrate 补
// 列即幂等）：NULL = 从未缓存，0 = 远端已消失，其余 = state_json 内容的 FNV-64
// 指纹。worker 重启后内存 diff 丢失不再全量重写，两个写者也不会重复写同一份
// 内容。收尾写完成记录（运行器不替迁移记，漏写即每次启动重跑）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1805200000000NasubPlacementStateHash)
}

func _1805200000000NasubPlacementStateHash(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.ChannelPlacement{}); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
