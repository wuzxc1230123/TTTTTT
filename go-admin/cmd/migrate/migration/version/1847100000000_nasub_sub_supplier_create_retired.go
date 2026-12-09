package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 子供应商创建端点下线（子供应商概念退役：结算只按供应商出账，存量账号
// 只剩清单/编辑/启停）。路由与处理器已随代码删除；这里把配套的登记一并
// 摘掉，接口表、菜单树与代码回到同一口径：
//
//  1. sys_api 9617（POST /api/v1/nasub/sub-suppliers，1817000000000 登记，
//     1819000000000 换的 handle）退场；
//  2. 「添加」按钮位 9569（NaSubSubSuppliersAdd / nasub:subsuppliers:add，
//     1819000000000 播种）退场——规则子行与授权先行，菜单行随后（删旧
//     建新的既定口径）。
//
// 幂等：删除按行，行不在即零行。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1847100000000NasubSubSupplierCreateRetired)
}

const (
	nasubSubSupplierCreateApi = 9617 // 子供应商创建端点（1817000000000 登记）
	nasubSubSupplierAddBtn    = 9569 // 子供应商「添加」按钮位（1819000000000 播种）
)

func _1847100000000NasubSubSupplierCreateRetired(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// DELETE 的错误按既定口径不检查（1819000000000 同款）：规则/授权
		// 表不是每个库都有，缺表的部署删个零行也不碍事。
		tx.Exec("DELETE FROM sys_api WHERE id = ?", nasubSubSupplierCreateApi)
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_menu_menu_id = ?", nasubSubSupplierAddBtn)
		tx.Exec("DELETE FROM sys_role_menu WHERE menu_id = ?", nasubSubSupplierAddBtn)
		tx.Exec("DELETE FROM sys_menu WHERE menu_id = ?", nasubSubSupplierAddBtn)
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
