package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 投放补推放弃的终态标记（nasub_channel_placement.abandoned）：GiveUpDirty
// 停泊的投放保留脏标志（与站点不一致的事实），但不再是一次在途的投递——
// 派生口径须排除，否则一个停泊渠道把批次状态与快照永久钉死。存量行按
// false 读（迁移前停泊的投放由失联页人工裁决后 MarkDirty 再入队即清账）。
// AutoMigrate 补列即幂等。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1807600000000NasubPlacementAbandoned)
}

func _1807600000000NasubPlacementAbandoned(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.ChannelPlacement{}); err != nil {
		return err
	}
	return db.Create(&common.Migration{Version: version}).Error
}
