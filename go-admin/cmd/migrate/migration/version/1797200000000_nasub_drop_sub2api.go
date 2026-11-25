package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// sub2api 方言退役（连同描述符框架整体删除）：存量 sub2api/subapi 站点的
// 模板停用——对应渠道照常保留（历史与结算引用站点行），只是不能再据此
// 上号；站点行不动，重启后 openPool 以「未知站点类型」写入 Reason，列表
// 自然显示不可用。UPDATE 天然幂等，重复执行安全。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1797200000000NasubDropSub2API)
}

func _1797200000000NasubDropSub2API(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(
			"UPDATE nasub_template SET enabled = false WHERE pool_id IN " +
				"(SELECT id FROM nasub_pool WHERE dialect IN ('sub2api', 'subapi'))",
		).Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
