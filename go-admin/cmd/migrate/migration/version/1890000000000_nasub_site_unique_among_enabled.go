package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 站点名称/地址的唯一性口径放宽到「启用站点之间」（2026-12-12）：结算方
// 式建站后不可改，选错的兜底路径是「停用旧站 → 新建正确口径的新站」，新
// 站常复用旧站的名称与地址——禁用行不得阻塞登记。DB 级唯一索引降级为普
// 通索引（MySQL 无部分索引，禁用行无法从唯一键里排除）；约束收口到应用
// 层：checkUnique 只对启用态查重，启用动作（SetStatus）做同名/同址冲突检
// 检查并点名冲突站点。无页面、无菜单、无 sys_api 变更。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1890000000000NasubSiteUniqueAmongEnabled)
}

func _1890000000000NasubSiteUniqueAmongEnabled(db *gorm.DB, version string) error {
	if !db.Migrator().HasTable(&models.Site{}) {
		return db.Create(&common.Migration{Version: version}).Error
	}
	// 索引按 Migrator 先删后建（跨方言；索引名与 gorm 默认命名一致，模型
	// 标签已是普通 index，重建即降级唯一性）。老库的索引由 uniqueIndex 标
	// 签建成；新装库的表已按新标签建成普通索引——重建同名索引幂等无害。
	for _, idx := range []string{"idx_nasub_site_name", "idx_nasub_site_base_url"} {
		if !db.Migrator().HasIndex(&models.Site{}, idx) {
			continue
		}
		if err := db.Migrator().DropIndex(&models.Site{}, idx); err != nil {
			return err
		}
		if err := db.Migrator().CreateIndex(&models.Site{}, idx); err != nil {
			return err
		}
	}
	return db.Create(&common.Migration{Version: version}).Error
}
