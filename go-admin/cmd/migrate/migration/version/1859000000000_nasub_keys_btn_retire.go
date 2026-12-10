package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 密钥管理动作收敛：配置重推与撤下两个操作下线（停启即重推——停启当场
// 下发站点，重启即重推），前端按钮与后端端点已随代码删除，这里把两条
// 失去操作的按钮位（9590 撤下 / 9591 配置重推，1841000000000 播的）一并
// 退场：sys_menu 行与其 sys_menu_api_rule / sys_role_menu 子行（删除按
// 行，行不在即零行，同 1854000000000 的退场口径）。9589（停用启用）与
// 9592（渠道测试）保留。幂等：删除按行。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1859000000000NasubKeysBtnRetire)
}

// 1841000000000 播的按钮位段：9589 停用启用（保留）/ 9590 撤下 / 9591 配
// 置重推（本迁移退场）/ 9592 渠道测试（保留）。
const (
	nasubAdminKeysOfflineBtn = 9590
	nasubAdminKeysRepushBtn  = 9591
)

func _1859000000000NasubKeysBtnRetire(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// DELETE 的错误不检查：规则/授权表不是每个库都有，缺表的部署删个
		// 零行也不碍事（1854000000000 同款口径）。
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_menu_menu_id = ?", nasubAdminKeysOfflineBtn)
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_menu_menu_id = ?", nasubAdminKeysRepushBtn)
		tx.Exec("DELETE FROM sys_role_menu WHERE menu_id = ?", nasubAdminKeysOfflineBtn)
		tx.Exec("DELETE FROM sys_role_menu WHERE menu_id = ?", nasubAdminKeysRepushBtn)
		tx.Exec("DELETE FROM sys_menu WHERE menu_id = ?", nasubAdminKeysOfflineBtn)
		tx.Exec("DELETE FROM sys_menu WHERE menu_id = ?", nasubAdminKeysRepushBtn)
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
