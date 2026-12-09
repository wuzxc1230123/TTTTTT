package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 结算记录上线（「配置与运维 · 结算记录」页 + 供应商管理行上的「结算」弹
// 窗），四件事一次做全：
//
//  1. nasub_settlement_bill / nasub_settlement_bill_item 建表（AutoMigrate
//     幂等）——worker 每日按「供应商 × 自然日 × 模型」从请求日志聚合出账，
//     折扣当场查站点推送规则；
//  2. sys_api 9658/9659/9660 登记（账单明细/单供应商清单/全库清单三个读
//     端点。号位说明：9656 工作台请求日志、9657 家族成员（1845000000000
//     登记）已占用——本迁移首次落号误占了 9657，1847200000000 修复迁移恢
//     复家族登记并把全库清单挪到 9660；此文件写的是修复后的终态号位，
//     新库直接落对，老库由修复迁移收敛）；
//  3. 菜单「配置与运维 9547 → 结算记录 9651」播种（9601-9650 是清场迁移
//     记过的死号段，9651 在其上、号位干净；sort 15 排在供应商管理 9580
//     之后）；结算面只读，没有按钮位；
//  4. sys_role_menu 授权 admin（admin 账号在 AuthCheckRole 里豁免 Enforce）。
//
// 幂等：AutoMigrate、upsert、NOT EXISTS 授权。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1847000000000NasubSettlements)
}

const (
	nasubSettlementsMenu = 9651 // 结算记录（页面）
	// 三个读端点的 sys_api 号位（见文件头第 2 条的号位说明）
	nasubSettlementsItemsApi    = 9658 // 账单明细
	nasubSettlementsSupplierApi = 9659 // 单供应商清单
	nasubSettlementsListApi     = 9660 // 全库清单
)

func _1847000000000NasubSettlements(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.SettlementBill{}, &models.SettlementBillItem{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		apis := []adminmodels.SysApi{
			{Id: nasubSettlementsItemsApi, Handle: "go-admin/app/nasub/apis.Settlements.Items", Title: "结算账单明细", Path: "/api/v1/nasub/settlements/:id/items", Type: "SYS", Action: "GET"},
			{Id: nasubSettlementsSupplierApi, Handle: "go-admin/app/nasub/apis.Settlements.SupplierSettlements", Title: "供应商结算账单", Path: "/api/v1/nasub/suppliers/:id/settlements", Type: "SYS", Action: "GET"},
			{Id: nasubSettlementsListApi, Handle: "go-admin/app/nasub/apis.Settlements.List", Title: "结算账单清单", Path: "/api/v1/nasub/settlements", Type: "SYS", Action: "GET"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 2. 菜单：「配置与运维 9547 → 结算记录 9651」----
		var dir adminmodels.SysMenu
		if err := tx.Where("menu_id = ?", nasubAdminOpsDir).First(&dir).Error; err != nil {
			return err // 目录由 1809000000000 播种；缺行说明迁移链断裂
		}
		page := adminmodels.SysMenu{MenuId: nasubSettlementsMenu, MenuName: "NaSubAdminSettlements",
			Title: "结算记录", Icon: "money", Path: "/nasub/admin/settlements",
			Paths:    dir.Paths + "/" + strconv.Itoa(nasubSettlementsMenu),
			MenuType: "C", ParentId: nasubAdminOpsDir, Component: "/nasub/admin/settlements/index",
			Sort: 15, Visible: "0", IsFrame: "1"}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}

		// ---- 3. 授权：页面授 admin（admin 账号豁免 Enforce）----
		var admin adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
			return err // 基础种子必然建 admin 角色；缺角色说明库未初始化
		}
		if err := tx.Exec(
			"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
			admin.RoleId, page.MenuId, admin.RoleId, page.MenuId).Error; err != nil {
			return err
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
