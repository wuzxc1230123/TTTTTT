package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 下线读侧四页：后台「数据看板」(9520)、「操作审计」(9521)，工作台「数据
// 看板」(9604)、「API 令牌」(9606)。菜单、角色关联、接口登记与 casbin 一并
// 清理；stats/tokens 的路由与服务已删（channels.Stats 留给程序接口用）。
// nasub_api_token 表与程序接口鉴权不动：现有 ptl_ 令牌继续可用，只是不再
// 有管理入口。100/9101/9102 号种子已同步回改，这里兜底已跑过旧迁移的库。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549114NasubDropReadPages)
}

func _1794997549114NasubDropReadPages(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		paths := []string{
			"/api/v1/nasub/stats",
			"/api/v1/nasub/stats/users",
			"/api/v1/nasub/stats/channels",
			"/api/v1/nasub/stats/flow",
			"/api/v1/nasub/stats/perf",
			"/api/v1/nasub/tokens",
			"/api/v1/nasub/tokens/:id",
		}
		// 先删 sys_menu_api_rule 子行，否则 FK（sys_api_id / sys_menu_menu_id）
		// 会阻止下面 sys_api、sys_menu 的删除
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_menu_menu_id IN (9520, 9521, 9604, 9606)"+
			" OR sys_api_id IN (SELECT id FROM sys_api WHERE path IN (?, ?, ?, ?, ?, ?, ?))",
			paths[0], paths[1], paths[2], paths[3], paths[4], paths[5], paths[6])
		for _, path := range paths {
			tx.Exec("DELETE FROM sys_api WHERE path = ?", path)
			tx.Exec("DELETE FROM casbin_rule WHERE v1 = ?", path)
		}
		for _, menuID := range []int{9520, 9521, 9604, 9606} {
			tx.Exec("DELETE FROM sys_role_menu WHERE menu_id = ?", menuID)
			tx.Exec("DELETE FROM sys_menu WHERE menu_id = ?", menuID)
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
