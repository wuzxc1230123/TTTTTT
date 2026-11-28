package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 站点登录会话持久化（登录凭据接入的站点）：连接器的登录会话（access
// token + 轮换 refresh cookie）经 NewAPI 子密钥密封后存站点行
// login_session 列 —— 进程重启/重建容器后经刷新链接续同一会话，不再
// 每个重启都向站点新登录一次（站点并发会话数有上限 AUTH_SESSION_LIMIT，
// 会话 30 天才过期，累积即锁死管理连接）。worker 另有 5 分钟一轮的
// sessionRenewLoop 主动续期，站点再无流量也保活。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1798800000000NasubPoolLoginSession)
}

func _1798800000000NasubPoolLoginSession(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// HasColumn 守卫与 1798000000000 同款：nasub 表是按现模型 AutoMigrate
		// 的，全新库在走到这里之前 login_session 列就已经存在，裸 AddColumn
		// 会以 Duplicate column 卡死迁移链（老库有版本号记录跳过，只有全新库暴露）。
		if !tx.Migrator().HasColumn(&models.Pool{}, "login_session") {
			if err := tx.Migrator().AddColumn(&models.Pool{}, "LoginSession"); err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
