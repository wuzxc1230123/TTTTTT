package version

import (
	"runtime"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
	"gorm.io/gorm"
)

// 模板绑定渠道分组：模板不再直接选渠道类型，改为绑定 nasub_channel_group
// （分组唯一持有类型，绑分组即定类型）。两件事：
//  1. nasub_template 加 group_id 列（绑定的分组 id，0 = 未绑定）；
//  2. 按类型的派生快照回填：channel_type 已有分组的存量模板把 group_id
//     指到该分组（逐分组 UPDATE，方言中立、幂等）；类型尚无分组的模板
//     保持未绑定——功能不受影响（快照类型继续生效），下次编辑时补选一次
//     分组（保存即锁定）。
//
// 幂等：AutoMigrate 补列；回填以 group_id = 0 为界，重复执行不改动。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1801800000000NasubTemplateGroup)
}

func _1801800000000NasubTemplateGroup(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.Template{}); err != nil {
			return err
		}
		// 模板分组绑定后来改为多选（group_ids 列接管，group_id 列由
		// 1804800000000 删除）：全新库按新模型建表、本就没有 group_id 列，
		// 单选回填无从谈起——只记版本；本迁移的加列与回填只服务历史存量库。
		if !tx.Migrator().HasColumn("nasub_template", "group_id") {
			return tx.Create(&common.Migration{Version: version}).Error
		}
		var groups []models.ChannelGroup
		if err := tx.Find(&groups).Error; err != nil {
			return err
		}
		for _, g := range groups {
			if err := tx.Model(&models.Template{}).
				Where("group_id = 0 AND channel_type = ?", g.ChannelType).
				Update("group_id", g.Id).Error; err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
