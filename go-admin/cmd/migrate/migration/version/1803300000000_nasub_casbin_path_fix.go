package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 修复一批写坏的 casbin 行：1802400000000（失联渠道）/ 1802500000000（代理
// 池）/ 1802600000000（全量复刻）/ 1803100000000（批次主表授权）把 HTTP 方法
// 写进了 v1 路径字段（"GET /api/v1/…"），而 AuthCheckRole 按
// Enforce(角色, 路径, 方法) 匹配裸路径——这些行永远匹配不上，授权形同虚设，
// 对应接口对 nasub 系与工作台角色一律 403（仅平台 admin 账号因豁免未暴露）。
//
// 处理：v1 剥掉方法前缀（方法本就落 v2，保持不动），剥完与既有正确行去重
// （只留最小 id）。源头迁移已同批改为正确格式，本迁移管已应用过的库。
// 幂等：无坏行时零改动。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1803300000000NasubCasbinPathFix)
}

func _1803300000000NasubCasbinPathFix(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// v1 = "GET /api/v1/…" → "/api/v1/…"（首个空格后）
		if err := tx.Exec(
			"UPDATE casbin_rule SET v1 = SUBSTRING(v1, LOCATE(' ', v1) + 1) " +
				"WHERE v1 REGEXP '^(GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS) /'").Error; err != nil {
			return err
		}
		// 剥完可能撞上同键的正确行：按七元组去重，只留最小 id
		if err := tx.Exec(
			"DELETE cr1 FROM casbin_rule cr1 JOIN casbin_rule cr2 " +
				"ON cr1.ptype = cr2.ptype AND cr1.v0 = cr2.v0 AND cr1.v1 = cr2.v1 AND cr1.v2 = cr2.v2 " +
				"AND cr1.v3 = cr2.v3 AND cr1.v4 = cr2.v4 AND cr1.v5 = cr2.v5 AND cr1.id > cr2.id").Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
