package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 工作台「结账记录」改挂结账日志页（复用后台 /nasub/settlement-log 的组件），
// 路由 /portal/settlements → /portal/settlement-log；数据范围服务端收口为
// 家族口径（本人+名下子供应商，见 ListAllSettlements）。两件事：
//  1. 菜单 9605 改组件与路由（标题仍「结账记录」，门户自己的叫法）；
//     授权不动——菜单本就授了 nasub_portal / nasub_portal_master，
//     接口 GET /settlements/all 也早已授 portal（1794997549118）并随
//     基线复制给了 master/sub；
//  2. 下线旧页的汇总接口 GET /api/v1/nasub/settlements（我的结账）：
//     唯一调用方就是被替换的旧页。接口登记（sys_api 9534，1794997549100
//     种的种子）、casbin（各角色）与 sys_menu_api_rule 子行一并清理。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1804200000000NasubPortalSettlementLog)
}

func _1804200000000NasubPortalSettlementLog(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 1) 菜单 9605 换组件与路由（upsert 按非零字段 Updates，全字段重申）
		menu := adminmodels.SysMenu{MenuId: 9605, MenuName: "NaSubSettlements", Title: "结账记录",
			Icon: "money", Path: "/portal/settlement-log", MenuType: "C", ParentId: 9600,
			Component: "/nasub/settlement-log/index", Sort: 4, Visible: "0", IsFrame: "1"}
		menu.Paths = "/0/9600/9605"
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", menu.MenuId, &menu); err != nil {
			return err
		}

		// 2) 下线 GET /api/v1/nasub/settlements：先删 sys_menu_api_rule 子行，
		//    否则 FK 挡住 sys_api 的删除（同 1801500000000 的做法）
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_api_id IN " +
			"(SELECT id FROM sys_api WHERE path = '/api/v1/nasub/settlements')")
		tx.Exec("DELETE FROM sys_api WHERE path = '/api/v1/nasub/settlements'")
		tx.Exec("DELETE FROM casbin_rule WHERE ptype = 'p' AND v1 = '/api/v1/nasub/settlements' AND v2 = 'GET'")
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
