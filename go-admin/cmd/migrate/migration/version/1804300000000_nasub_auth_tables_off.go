package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 两步验证相关的两张死表回收：
//   - nasub_auth_flow：敏感操作 proof（P1 密码版）的短命状态表，proof 功能
//     下线后就没有写入方（1794997549099 的迁移注释里记了这件事），worker
//     里每分钟的过期清理也随之摘除——表留着只占 information_schema 的一行。
//   - nasub_auth_factor：两步验证因子表（1794997549103 建的），因子服务
//     从未上线，全仓没有一行读写它的代码。
//
// 两张表都没有数据需要保留：flow 的行在 proof 下线时就过期完了，factor
// 从未有过一行。幂等：DROP TABLE IF EXISTS。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1804300000000NasubAuthTablesOff)
}

func _1804300000000NasubAuthTablesOff(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		for _, table := range []string{"nasub_auth_factor", "nasub_auth_flow"} {
			if err := tx.Exec("DROP TABLE IF EXISTS `" + table + "`").Error; err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
