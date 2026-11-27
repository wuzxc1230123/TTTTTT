package version

import (
	"runtime"
	"strings"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「模型配置」重置：把 8 个类型的清单整体还原为 1797400000000 的种子值。
// 与种子的 insert-if-absent 不同，这里是清空重种——管理员在页面上的任何
// 增删（含误点「解除限制」删掉的行）都回到现役名单。种子仍是一次性初始
// 默认：此后上新走页面配置，不再加迁移。
//
// 必须先 Unscoped 清空：TypeModels 带软删（ModelTime），软删行仍占
// channel_type 唯一索引，不清干净重种会撞 1062。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1797700000000NasubTypeModelsReseed)
}

func _1797700000000NasubTypeModelsReseed(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Unscoped().Where("1 = 1").Delete(&models.TypeModels{}).Error; err != nil {
			return err
		}
		for _, t := range models.AllowedChannelTypes {
			names, ok := typeModelsSeed[t]
			if !ok || len(names) == 0 {
				continue
			}
			row := models.TypeModels{ChannelType: t, Models: strings.Join(names, ",")}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
