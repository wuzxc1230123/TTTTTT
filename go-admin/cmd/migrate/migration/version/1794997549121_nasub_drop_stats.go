package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 下线数据看板：`GET /api/v1/nasub/stats` 的路由、handler 与前端看板一并
// 移除（首页改为不含统计的欢迎页）。这里按 path 清掉接口登记与全部角色的
// casbin 授权——9119 的种子文件不动（历史），本迁移是运行库的清理路径。
// 不碰任何 sys_menu（看板没有菜单行；9520 已是结账日志，勿动）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549121NasubDropStats)
}

func _1794997549121NasubDropStats(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		path := "/api/v1/nasub/stats"
		// 先删子行，否则 FK 会阻止 sys_api 的删除
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_api_id IN (SELECT id FROM sys_api WHERE path = ?)", path)
		tx.Exec("DELETE FROM sys_api WHERE path = ?", path)
		tx.Exec("DELETE FROM casbin_rule WHERE v1 = ?", path)
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
