package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「可选模型」更名「模型配置」：子母页面语义 clearer——左边选渠道类型，
// 右边配置该类型可选的模型（即模板表单模型字段的白名单来源）。
// 只改 title；menu_name（NaSubTypeModels）不动，前端 keep-alive 与
// en-US/menu 的键控都不受影响。按钮 9529 与接口 9564-9565 不动。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1797600000000NasubTypeModelsMenuTitle)
}

const nasubTypeModelsMenuID = 9528

func _1797600000000NasubTypeModelsMenuTitle(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&adminmodels.SysMenu{}).
			Where("menu_id = ?", nasubTypeModelsMenuID).
			Update("title", "模型配置").Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
