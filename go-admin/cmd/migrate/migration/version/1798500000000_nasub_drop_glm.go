package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 下线 Zhipu GLM 供应商（new-api 渠道号 26）：AllowedChannelTypes 白名单
// 已移除 26（模板创建/「可选模型」保存随之拒绝），种子迁移不再种它的清单。
// 本迁移只清已安装库里种下的那条「可选模型」行；存量 GLM 模板行不动——
// 由管理员自行处置（列表按「Type 26」回退显示，保存会被白名单拦下）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1798500000000NasubDropGLM)
}

func _1798500000000NasubDropGLM(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM nasub_type_models WHERE channel_type = ?", 26).Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
