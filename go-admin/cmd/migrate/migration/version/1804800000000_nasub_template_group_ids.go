package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 渠道模板的分组绑定改多选：nasub_template.group_id（单分组）由 group_ids
// （逗号分隔 id，同 Models 的形状）接管——一个模板可入多个同类型分组，任一
// 分组的提交都能命中它。存量行按原单值回填；远端 new-api 分组同步改多选，
// group_name 列宽提到 255（AutoMigrate 随新模型加宽）。旧 group_id 列删除。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1804800000000NasubTemplateGroupIds)
}

func _1804800000000NasubTemplateGroupIds(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.Template{}); err != nil {
			return err
		}
		// 存量库才有旧单选列：全新库按新模型建表（只有 group_ids），无事
		// 可做。回填：int → varchar 的隐式转换 sqlite/MySQL 都支持。
		if tx.Migrator().HasColumn("nasub_template", "group_id") {
			if err := tx.Exec(`UPDATE nasub_template SET group_ids = group_id
				WHERE group_id > 0 AND (group_ids IS NULL OR group_ids = '')`).Error; err != nil {
				return err
			}
			if err := tx.Exec("ALTER TABLE nasub_template DROP COLUMN group_id").Error; err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
