package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 渠道同步推送改造：nasub_channel 加 label（标识，推送名 = 标识+时间戳+
// 随机4位），拆掉快照余额列（余额功能整体下线）；编辑与余额两个接口连同
// casbin、菜单按钮一并删除（页面只留启停）。sys_menu_api_rule 的子行先于
// 父行删除，否则外键会拦下 sys_api / sys_menu 的删除。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549113NasubChannelSyncPush)
}

func _1794997549113NasubChannelSyncPush(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 渠道标识列；存量行的标识取原名称，新行由服务层写入生成的推送名
		tx.Exec("ALTER TABLE nasub_channel ADD COLUMN label varchar(64) NOT NULL DEFAULT '' AFTER name")
		tx.Exec("UPDATE nasub_channel SET label = name WHERE label = ''")
		tx.Exec("ALTER TABLE nasub_channel DROP COLUMN cached_balance")
		// 编辑（PUT）与余额（POST balance）接口下线：同一 :id 路径还挂着
		// GET/DELETE，必须按 path+action 成对删除；先清 sys_menu_api_rule
		// 子行，再删 sys_api / casbin_rule；编辑按钮 9512 随功能一起删除
		dropped := []struct{ path, method string }{
			{"/api/v1/nasub/channels/:id", "PUT"},         // 编辑
			{"/api/v1/nasub/channels/:id/balance", "POST"}, // 余额
		}
		for _, d := range dropped {
			tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_api_id IN (SELECT id FROM sys_api WHERE path = ? AND action = ?)", d.path, d.method)
			tx.Exec("DELETE FROM sys_api WHERE path = ? AND action = ?", d.path, d.method)
			tx.Exec("DELETE FROM casbin_rule WHERE v1 = ? AND v2 = ?", d.path, d.method)
		}
		// 子行（sys_menu_api_rule / sys_role_menu）先于 sys_menu 删除，否则外键拦下父行
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_menu_menu_id = 9512")
		tx.Exec("DELETE FROM sys_role_menu WHERE menu_id = 9512")
		tx.Exec("DELETE FROM sys_menu WHERE menu_id = 9512")
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
