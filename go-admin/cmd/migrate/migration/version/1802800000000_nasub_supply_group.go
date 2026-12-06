package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 上传主表的渠道分组列（group_id）：批次修改（UpdateSupply）按它重跑「分类
// → 分组 → 模型」的交集匹配。历史行由子表渠道的模板回填（一个批次的渠道
// 都出自同一分组），无子表或模板已删的旧行保持 0——修改时表单必选分组，
// 提交即补上。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1802800000000NasubSupplyGroup)
}

func _1802800000000NasubSupplyGroup(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.Supply{}); err != nil {
			return err
		}
		// 回填：取该批次最新一条子表渠道的模板分组（sqlite/MySQL 都支持的
		// 关联子查询；模板软删的行取不到，保持 0）。模板的分组绑定后来改为
		// 多选（group_ids 接管，group_id 列删除）：全新库本就没有该列，无
		// 存量数据可回填——跳过。
		if tx.Migrator().HasColumn("nasub_template", "group_id") {
			if err := tx.Exec(`UPDATE nasub_supply SET group_id = (
				SELECT t.group_id FROM nasub_channel c
				JOIN nasub_template t ON t.id = c.template_id AND t.deleted_at = 0
				WHERE c.supply_id = nasub_supply.id AND c.deleted_at = 0
				ORDER BY c.id DESC LIMIT 1)
				WHERE group_id = 0 AND deleted_at = 0`).Error; err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
