package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 换钥未送达的标记（nasub_channel_placement.key_stale_at）：带新密钥的修改没
// 能送到的站点仍在跑上一把密钥，而方案 B 不存密钥、worker 的补推 patch 不带
// 密钥字段——config_dirty 被补推清掉之后，库里再没有任何字段能说出「这个
// 站点的密钥是旧的」。存量行按 0 读（迁移前的换钥未送达无从追溯，失联页
// 自迁移后的第一次换钥起可见）。
//
// 补列之后存量行读的是 NULL，不是 0（MySQL 与 sqlite 的 ADD COLUMN 都不带
// 缺省值）：Go 结构体扫描把 NULL 读成零值，SQL 谓词却把 `col = 0` 判成假。
// 1807600 补的 abandoned 正踩在这一格上——迁移前就有的投放行，在「投放仍
// 承载渠道」（livePlacementCond）与「批次投递在途」（syncSupplyStatusRollup）
// 两处判据里被 `p.abandoned = 0` 排除；只经状态启停的投放行没有任何写入会
// 碰这一列，NULL 会一直留着。两列在这里一并归零（AutoMigrate 补列即幂等）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1807700000000NasubPlacementKeyStale)
}

func _1807700000000NasubPlacementKeyStale(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.ChannelPlacement{}); err != nil {
		return err
	}
	for _, col := range []string{"key_stale_at", "abandoned"} {
		if err := db.Exec("UPDATE nasub_channel_placement SET " + col + " = 0 WHERE " + col + " IS NULL").Error; err != nil {
			return err
		}
	}
	return db.Create(&common.Migration{Version: version}).Error
}
