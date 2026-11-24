package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 渠道 CRUD 死面清理：详情/修改/余额/删除/恢复/取消投放六条接口撤登记。
// 页面重构后 UI 无任何调用方（面板只有列表/上号/测试/启停/密钥/折扣/重试），
// 程序 API 的供应商自删走 programapi 的 /api/channel/:id（SoftDelete），不走
// 这批路由。渠道的领域规则同步收紧为：不可改、不可删——上错了就停用，用量
// 与结算历史必须保全（对账/结算按渠道快照与水位回溯）。100 号种子已同步
// 回改，按钮位只留 9511 上号；这里兜底已跑过旧迁移的库（122 已清过 PUT 与
// balance，重删幂等）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1796700000000NasubDropChannelCrud)
}

func _1796700000000NasubDropChannelCrud(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		dead := []struct{ path, method string }{
			{"/api/v1/nasub/channels/:id", "GET"},
			{"/api/v1/nasub/channels/:id", "PUT"},
			{"/api/v1/nasub/channels/:id/balance", "POST"},
			{"/api/v1/nasub/channels/:id", "DELETE"},
			{"/api/v1/nasub/channels/:id/restore", "POST"},
			{"/api/v1/nasub/channels/:id/placements/:pool_id", "DELETE"},
		}
		// 先删 sys_menu_api_rule 子行，否则 FK 会阻止 sys_api 的删除
		for _, d := range dead {
			tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_api_id IN (SELECT id FROM sys_api WHERE path = ? AND action = ?)", d.path, d.method)
			tx.Exec("DELETE FROM sys_api WHERE path = ? AND action = ?", d.path, d.method)
			tx.Exec("DELETE FROM casbin_rule WHERE v1 = ? AND v2 = ?", d.path, d.method)
		}
		// 无 UI 权限点的四个渠道按钮位（修改/启停/测试/删除——面板动作按
		// 角色接口白名单放行，不经按钮 permission 串）
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_menu_menu_id IN (9512, 9513, 9514, 9515)")
		tx.Exec("DELETE FROM sys_role_menu WHERE menu_id IN (9512, 9513, 9514, 9515)")
		tx.Exec("DELETE FROM sys_menu WHERE menu_id IN (9512, 9513, 9514, 9515)")
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
