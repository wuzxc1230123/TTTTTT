package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 下线「代理池」：后台菜单 9536（/nasub/admin/proxypool）与按钮位 9537、
// 接口登记 /api/v1/nasub/proxy-pool（列表/入库与 :id 的修改/删除）与表
// nasub_proxy_pool 一并清理；匹配上号代理留空改回直连。建这些行的
// 1801100000000 号种子已改为只补 model_mapping 列，这里兜底已跑过旧
// 迁移的库。casbin 按路径删，sys_role_menu 按 menu_id 删，覆盖所有复制过
// 该菜单/策略的角色。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1801400000000NasubDropProxyPool)
}

func _1801400000000NasubDropProxyPool(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DROP TABLE IF EXISTS nasub_proxy_pool").Error; err != nil {
			return err
		}
		// 先删 sys_menu_api_rule 子行，否则 FK（sys_api_id / sys_menu_menu_id）
		// 会阻止下面 sys_api、sys_menu 的删除
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_menu_menu_id IN (9536, 9537)" +
			" OR sys_api_id IN (SELECT id FROM sys_api WHERE path LIKE '/api/v1/nasub/proxy-pool%')")
		tx.Exec("DELETE FROM sys_api WHERE path LIKE '/api/v1/nasub/proxy-pool%'")
		tx.Exec("DELETE FROM casbin_rule WHERE v1 LIKE '/api/v1/nasub/proxy-pool%'")
		tx.Exec("DELETE FROM sys_role_menu WHERE menu_id IN (9536, 9537)")
		tx.Exec("DELETE FROM sys_menu WHERE menu_id IN (9536, 9537)")
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
