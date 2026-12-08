package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 主密钥的封存校验值表（nasub_master_check，单行）。进程启动时先解这一行，
// 解不开——手里的主密钥不是封存库内凭据的那一把——就拒绝启动
// （runtime.verifyMasterKey，方案决策点 D4）。此前换钥部署不报错：站点一条条
// 「打不开」，日志里没有一行说得出钥匙换了。
//
// 只建表，不写行：校验值由第一次启动时核对过库内密文之后自己写入。
// 幂等：AutoMigrate。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1808000000000NasubMasterCheck)
}

func _1808000000000NasubMasterCheck(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.MasterCheck{}); err != nil {
		return err
	}
	return db.Create(&common.Migration{Version: version}).Error
}
