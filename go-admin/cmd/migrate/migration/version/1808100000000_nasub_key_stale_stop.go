package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「旧钥投放已停」标记列（nasub_channel_placement.key_stale_stopped，Unix
// 秒，0 = 未停）：站点恢复可达后，带 key_stale_at（换钥未送达）的投放不
// 允许再带着旧密钥恢复服务——worker 把该投放停掉并记下时刻；重新提交密钥
// 送达即清零、按 want_status 重新收敛（方案决策点 D3C）。存量行按 0 读
// （迁移前已在跑旧钥的站点由恢复轮当场停掉）。AutoMigrate 补列即幂等。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1808100000000NasubKeyStaleStop)
}

func _1808100000000NasubKeyStaleStop(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.ChannelPlacement{}); err != nil {
		return err
	}
	return db.Create(&common.Migration{Version: version}).Error
}
