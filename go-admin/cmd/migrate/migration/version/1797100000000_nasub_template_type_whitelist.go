package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 供应商收敛到大厂白名单（models.AllowedChannelTypes）：白名单外的存量
// 模板停用——对应渠道照常可用（已在 new-api 里），只是不能再据此上号；
// 需要放开时改白名单后手动重新启用即可。UPDATE 天然幂等，重复执行安全。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1797100000000NasubTemplateTypeWhitelist)
}

func _1797100000000NasubTemplateTypeWhitelist(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(
			"UPDATE nasub_template SET enabled = false WHERE channel_type NOT IN ?",
			models.AllowedChannelTypes,
		).Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
