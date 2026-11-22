package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 渠道模板拆除「允许自定义地址 / extra / 测试模型」三个字段：界面与
// 后端模块均已移除，这里删掉 nasub_template 的对应列（extra 恒为 {}、
// 测试模型自动取所选第一个模型、渠道恒用模板地址）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549111NasubTemplateDropFields)
}

func _1794997549111NasubTemplateDropFields(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		for _, col := range []string{"allow_custom_base_url", "test_model", "extra"} {
			tx.Exec("ALTER TABLE nasub_template DROP COLUMN " + col)
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
