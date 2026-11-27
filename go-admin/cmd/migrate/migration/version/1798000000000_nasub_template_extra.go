package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 渠道模板补齐 new-api 透传字段（对齐上 Key 运营工具的模板体系）：
// nasub_template 加 extra(json, 模型映射/请求头覆盖/参数覆盖/状态码映射/
// 区域 other/标签/组织/自动禁用的基线)、test_model(varchar, 空则取所选
// 第一个模型——曾在 1794997549111 删除，产品演进重新引入)、proxy_sealed
// (blob, secret.Box 加密的 socks5 出口地址)。列存在性检查让重复执行安全。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1798000000000NasubTemplateExtra)
}

func _1798000000000NasubTemplateExtra(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if !tx.Migrator().HasColumn(&models.Template{}, "extra") {
			if err := tx.Migrator().AddColumn(&models.Template{}, "Extra"); err != nil {
				return err
			}
		}
		if !tx.Migrator().HasColumn(&models.Template{}, "test_model") {
			if err := tx.Migrator().AddColumn(&models.Template{}, "TestModel"); err != nil {
				return err
			}
		}
		if !tx.Migrator().HasColumn(&models.Template{}, "proxy_sealed") {
			if err := tx.Migrator().AddColumn(&models.Template{}, "ProxySealed"); err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
