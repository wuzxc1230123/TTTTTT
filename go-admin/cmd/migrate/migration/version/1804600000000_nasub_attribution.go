package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 失联归因与上号健壮性三列（AutoMigrate 补列即幂等）：
// 1) nasub_pool.service_identity —— 本系统在该站点上的服务身份（用户名，
//    非密）：站点审计行的操作者与它相等 = 我方推送的回声；不等 = 站点
//    带外改动。连接层开池时自动发现（登录模式取登录名；PAT 模式经
//    /api/user/self）并回写站点行；老库空列 = 发现前，归因降级来源不明。
// 2) nasub_channel_placement.external_note —— 最近一次站点带外改动的
//    归因（操作人/动作/时间 JSON）：失联渠道页「来源」列的数据源。
//    我方自己的推送不落此列。
// 3) nasub_supply.request_id —— 提交幂等键（客户端 UUID，可空，唯一）：
//    重复提交命中唯一键即返回原批次，不再建出第二份渠道。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1804600000000NasubAttribution)
}

// 收尾照例写完成记录：运行器不替迁移记（迁移在自己的事务里写），漏写的
// 迁移每次启动都重跑一遍、status 永远报未应用。
func _1804600000000NasubAttribution(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.Pool{}, &models.ChannelPlacement{}, &models.Supply{}); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
