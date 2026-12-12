package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 站点模块勾选 + 第二种结算方式（2026-12-12）：nasub_site 加 modules
// （可选模块 API 启用清单 JSON，空=全开——存量站点行为不变）与 settle_mode
// （log=现行日志结算 / quota_daily=每日额度差值，建站选定不可改）两列；
// 新表 nasub_site_quota_day 存方式2的渠道每日收盘读数。无页面、无菜单、
// 无 sys_api 变更——加列与建表而已。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1888000000000NasubSiteModulesSettleMode)
}

func _1888000000000NasubSiteModulesSettleMode(db *gorm.DB, version string) error {
	if db.Migrator().HasTable(&models.Site{}) {
		for _, field := range []string{"Modules", "SettleMode"} {
			if !db.Migrator().HasColumn(&models.Site{}, field) {
				if err := db.Migrator().AddColumn(&models.Site{}, field); err != nil {
					return err
				}
			}
		}
		// default:'log' 只对新行生效，历史行可能落空串——统一归到方式1。
		if err := db.Exec("UPDATE nasub_site SET settle_mode = 'log' WHERE settle_mode = '' OR settle_mode IS NULL").Error; err != nil {
			return err
		}
	}
	if err := db.AutoMigrate(&models.SiteQuotaDay{}); err != nil {
		return err
	}
	return db.Create(&common.Migration{Version: version}).Error
}
