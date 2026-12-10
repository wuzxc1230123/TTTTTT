package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 请求错误日志上线（渠道明细成功率列的数据源）：nasub_key_error_log 与消
// 费日志同构同源——同步 worker 同一趟窗口按类型分Route（2 消费 / 5 错
// 误）抄回，幂等键、保留期、清理口径与消费日志完全一致。AutoMigrate 带出
// 全表与索引；错误体量远小于消费，不分区（保留期清理走分批 DELETE，与测
// 试 SQLite 同一路径）。幂等：AutoMigrate。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1861000000000NasubKeyErrorLog)
}

func _1861000000000NasubKeyErrorLog(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.KeyErrorLog{}); err != nil {
		return err
	}
	return db.Create(&common.Migration{Version: version}).Error
}
