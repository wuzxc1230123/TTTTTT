package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 站点删除能力整体下线。种子登记过「删站点（级联清理投放与同步数据）」
// 的接口、权限树上的“删除”按钮和初始模板的授权，但实现从未落地——后端
// 没有 Remove handler，页面没有删除入口；站点是同步与投放数据的锚点，
// 本就不该随手删。留着这条空挂的授权只会误导：授了权的人以为删得掉，
// 权限树里多一个永远没有入口的按钮。接口按 path+action 匹配（执行过
// server -a 重新注册的库 id 与种子不同），按钮按 menu_name 匹配，连带
// 清掉角色授权与 Casbin 策略——入口没了，授出去的策略一并收回。幂等。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1804500000000NasubPoolNoDelete)
}

func _1804500000000NasubPoolNoDelete(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		const (
			poolPath   = "/api/v1/nasub/pools/:id"
			poolAction = "DELETE"
			delButton  = "NaSubPoolsDelete"
		)
		// 接口本身，及其挂在菜单上的关联行（many2many sys_menu_api_rule）。
		var apiIds []int
		if err := tx.Raw("SELECT id FROM sys_api WHERE path = ? AND action = ?",
			poolPath, poolAction).Scan(&apiIds).Error; err != nil {
			return err
		}
		if len(apiIds) > 0 {
			if err := tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_api_id IN ?", apiIds).Error; err != nil {
				return err
			}
			if err := tx.Exec("DELETE FROM sys_api WHERE id IN ?", apiIds).Error; err != nil {
				return err
			}
		}
		// 权限树上的「删除」按钮，与其授出去的角色行。
		if err := tx.Exec(
			"DELETE FROM sys_role_menu WHERE menu_id IN (SELECT menu_id FROM sys_menu WHERE menu_name = ?)",
			delButton,
		).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM sys_menu WHERE menu_name = ?", delButton).Error; err != nil {
			return err
		}
		// Casbin 策略：casbin_rule 由适配器裸建表（种子里也是裸 SQL 写它），
		// 这里同样绕过模型；不限定角色，谁被授过都收回。
		if err := tx.Exec(
			"DELETE FROM casbin_rule WHERE ptype = 'p' AND v1 = ? AND v2 = ?", poolPath, poolAction,
		).Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
