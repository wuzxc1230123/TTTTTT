package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 加固清理：①删两条指向不存在路由的死授权（UpdateChannel 的 PUT 与已删的
// ChannelBalance——handler/路由都不在了，白名单里留着只会误导审计）；②删
// 死菜单 9607「操作记录」（组件 views/nasub/audit-logs/index 从未落地，
// 供应商点了是空页）；③给供应商角色放开投放重试（上号改异步后，推送失败
// 的渠道供应商可自行重试，无需管理员）；④AutoMigrate 补列表与队列扫描的
// 索引（gorm tag 已加，AutoMigrate 幂等补建）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549122NasubHardening)
}

func _1794997549122NasubHardening(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// ① 死授权：路由不存在（无 handler、无路由注册）
		for _, dead := range []struct{ path, method string }{
			{"/api/v1/nasub/channels/:id", "PUT"},
			{"/api/v1/nasub/channels/:id/balance", "POST"},
		} {
			tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_api_id IN (SELECT id FROM sys_api WHERE path = ? AND action = ?)", dead.path, dead.method)
			tx.Exec("DELETE FROM sys_api WHERE path = ? AND action = ?", dead.path, dead.method)
			tx.Exec("DELETE FROM casbin_rule WHERE v1 = ? AND v2 = ?", dead.path, dead.method)
		}

		// ② 死菜单 9607 及其角色关联
		tx.Exec("DELETE FROM sys_role_menu WHERE menu_id = 9607")
		tx.Exec("DELETE FROM sys_menu WHERE menu_id = 9607")

		// ③ 供应商可重试自己的投放（sys_api 9522 已在 §4.9 种子登记）
		tx.Exec(
			"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
			roleNasubPortal, "/api/v1/nasub/channels/:id/placements/:pool_id/retry", "POST",
			roleNasubPortal, "/api/v1/nasub/channels/:id/placements/:pool_id/retry", "POST")

		// ④ 列表/队列扫描索引：channel 的归属列、placement 的认领列
		if err := tx.AutoMigrate(&models.Channel{}, &models.ChannelPlacement{}); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
