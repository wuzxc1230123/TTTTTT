package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// nasub_channel.models_upload / models_synced —— 上号冻结交集与同步现值两列
// （AutoMigrate 补列即幂等）：models_upload 在上号落库时写入一次（请求模型 ∩
// 命中模板模型的交集），之后编辑模型范围（SetKey）与同步链路都不碰；
// models_synced 由 worker 快照轮与编辑后的 recache 刷新（空读保留旧值）。
// 存量行两列为空，读侧回退 spec.models（见 service/channels 的 item）。
// 不做存量回填：老行未被改过范围时 spec.models 即真实交集。
// 收尾写完成记录（运行器不替迁移记，漏写即每次启动重跑）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1805800000000NasubChannelModels)
}

func _1805800000000NasubChannelModels(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.Channel{}); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
