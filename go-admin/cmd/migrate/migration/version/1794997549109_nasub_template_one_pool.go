package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 渠道模板改为一个模板对应一个站点：nasub_template 加 pool_id 列并从
// nasub_template_pool（按 seq 取最前）回填，分组改为随站点同步（回填为
// 站点名），删掉 join 表；登记保存/快捷启停的新路由（保存路由加 proof）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549109NasubTemplateOnePool)
}

func _1794997549109NasubTemplateOnePool(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 列 + 回填：一个模板对应一个站点（原多池取 seq 最前的 lead 池）
		tx.Exec("ALTER TABLE nasub_template ADD COLUMN pool_id bigint NOT NULL DEFAULT 0")
		tx.Exec(`UPDATE nasub_template t SET pool_id = COALESCE((
			SELECT tp.pool_id FROM nasub_template_pool tp
			WHERE tp.template_id = t.id ORDER BY tp.seq, tp.pool_id LIMIT 1), 0)`)
		tx.Exec("CREATE INDEX idx_nasub_template_pool_id ON nasub_template (pool_id)")
		// 分组和站点同步：分组 = 站点名
		tx.Exec("UPDATE nasub_template t JOIN nasub_pool p ON p.id = t.pool_id SET t.group_name = p.name")
		// join 表退役
		tx.Exec("DROP TABLE IF EXISTS nasub_template_pool")

		// 新路由：快捷启停（PUT /:id/status）；PUT /:id 变为需 proof，路径不变无需重登
		apis := []adminmodels.SysApi{
			{Id: nasubApiP2Base + 47, Handle: "go-admin/app/nasub/apis.Templates.Status", Title: "模板快捷启停", Path: "/api/v1/nasub/templates/:id/status", Type: "SYS", Action: "PUT"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}
		// 模板路由的可见面统一走 admin 的 sys_role_menu 固化口径
		// （1800700000000），admin 账号豁免 Enforce，不再单独授角色模板。
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
