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

// 结算单重设计上线（勾选未结账单按汇率落「母表 + 子表」结算单），六件事
// 一次做全：
//
//  1. nasub_settlement_order（母表：合计快照/汇率/结算金额/备注/经手人）与
//     nasub_settlement_order_item（子表：逐模型用量/折扣/金额 = 汇率 × 用
//     量 × 折扣）建表、nasub_settlement_bill 补 settlement_id 列
//     （AutoMigrate 幂等）——账单只承载消耗（用量 + 逐模型折扣），钱的故
//     事全部在结算单上；账单经 settlement_id 挂进结算单（0 = 未结算），
//     结算单详情反查该列列出关联账单（「这次结的是哪几天的账」）；
//  2. 旧锚点退场：nasub_settlement_mark 删表——「结算到哪天」的锚点语义被
//     结算单接棒（勾选集合 + 母表 SettledThrough 展示口径）；
//  3. 旧登记退场：sys_api 9668（POST /nasub/settlements/mark）与菜单按钮
//     9654（标记结算，含 sys_menu_api_rule / sys_role_menu 子行——
//     1847100000000 同款口径：删除按行，行不在即零行）；
//  4. sys_api 9670/9671/9672 登记（结算 / 结算单视图 / 结算单修改——9669
//     已被重算占用，顺延三号）；
//  5. 菜单按钮播种：「供应商管理 9580 → 结算 9656」（结算入口在供应商
//     行上：勾选未结账单落结算单；9656 是 sys_menu 的下一个空号：9654 随
//     本迁移退场、9655 归重算）与「结算记录 9651 → 修改结算 9657」（改母
//     表汇率/结算金额/备注）；权限键 nasub:suppliers:settle 与
//     nasub:settlements:edit；
//  6. sys_role_menu 授权 admin（admin 账号在 AuthCheckRole 里豁免 Enforce）。
//
// 幂等：AutoMigrate、upsert、NOT EXISTS 授权、删除按行。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1854000000000NasubSettlementOrder)
}

const (
	nasubSettleApi    = 9670 // POST /nasub/settlements/settle（结算）
	nasubOrderViewApi = 9671 // GET  /nasub/settlements/orders/:id（结算单视图）
	nasubOrderEditApi = 9672 // PUT  /nasub/settlements/orders/:id（结算单修改）
	// 按钮位：9654（标记结算）随本迁移退场，9656 起落新号
	nasubSuppliersSettleMenu = 9656 // 供应商管理 → 结算（按钮）
	nasubSettlementsEditMenu = 9657 // 结算记录 → 修改结算（按钮）
	// 旧锚点登记（1851000000000 落的，随本迁移退场）
	nasubSettlementMarkMenuRetired = 9654
	nasubSettlementMarkApiRetired  = 9668
)

func _1854000000000NasubSettlementOrder(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.SettlementOrder{}, &models.SettlementOrderItem{}, &models.SettlementBill{}); err != nil {
		return err
	}
	// 旧锚点表退场：标记结算被结算单接棒。HasTable 兜底（老库 1851 建过、
	// 新库由 1851 建后随即删；两头的删除都幂等）。
	if db.Migrator().HasTable("nasub_settlement_mark") {
		if err := db.Migrator().DropTable("nasub_settlement_mark"); err != nil {
			return err
		}
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 旧登记退场（DELETE 的错误按 1847100000000 口径不检查：
		// 规则/授权表不是每个库都有，缺表的部署删个零行也不碍事）----
		tx.Exec("DELETE FROM sys_api WHERE id = ?", nasubSettlementMarkApiRetired)
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_menu_menu_id = ?", nasubSettlementMarkMenuRetired)
		tx.Exec("DELETE FROM sys_role_menu WHERE menu_id = ?", nasubSettlementMarkMenuRetired)
		tx.Exec("DELETE FROM sys_menu WHERE menu_id = ?", nasubSettlementMarkMenuRetired)

		// ---- 2. 接口登记 ----
		apis := []adminmodels.SysApi{
			{Id: nasubSettleApi, Handle: "go-admin/app/nasub/apis.Settlements.Settle", Title: "结算", Path: "/api/v1/nasub/settlements/settle", Type: "SYS", Action: "POST"},
			{Id: nasubOrderViewApi, Handle: "go-admin/app/nasub/apis.Settlements.Order", Title: "结算单视图", Path: "/api/v1/nasub/settlements/orders/:id", Type: "SYS", Action: "GET"},
			{Id: nasubOrderEditApi, Handle: "go-admin/app/nasub/apis.Settlements.UpdateOrder", Title: "结算单修改", Path: "/api/v1/nasub/settlements/orders/:id", Type: "SYS", Action: "PUT"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		// ---- 3. 按钮：供应商管理 → 结算 9656；结算记录 → 修改结算 9657 ----
		var suppliersPage, settlementsPage adminmodels.SysMenu
		if err := tx.Where("menu_id = ?", nasubSuppliersMenu).First(&suppliersPage).Error; err != nil {
			return err // 页面由 1827000000000 播种；缺行说明迁移链断裂
		}
		if err := tx.Where("menu_id = ?", nasubSettlementsMenu).First(&settlementsPage).Error; err != nil {
			return err // 页面由 1847000000000 播种；缺行说明迁移链断裂
		}
		buttons := []adminmodels.SysMenu{
			{MenuId: nasubSuppliersSettleMenu, MenuName: "NaSubSuppliersSettle",
				Title: "结算", MenuType: "F", ParentId: nasubSuppliersMenu,
				Permission: "nasub:suppliers:settle", Sort: 4, Visible: "0", IsFrame: "1"},
			{MenuId: nasubSettlementsEditMenu, MenuName: "NaSubSettlementsEdit",
				Title: "修改结算", MenuType: "F", ParentId: nasubSettlementsMenu,
				Permission: "nasub:settlements:edit", Sort: 1, Visible: "0", IsFrame: "1"},
		}
		buttons[0].Paths = suppliersPage.Paths + "/" + strconv.Itoa(buttons[0].MenuId)
		buttons[1].Paths = settlementsPage.Paths + "/" + strconv.Itoa(buttons[1].MenuId)
		for i := range buttons {
			if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", buttons[i].MenuId, &buttons[i]); err != nil {
				return err
			}
		}

		// ---- 4. 授权：按钮授 admin（admin 账号豁免 Enforce）----
		var admin adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
			return err // 基础种子必然建 admin 角色；缺角色说明库未初始化
		}
		for _, btn := range buttons {
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				admin.RoleId, btn.MenuId, admin.RoleId, btn.MenuId).Error; err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
