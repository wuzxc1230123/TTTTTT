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

// 结算两件加固上线，三件事一次做全：
//
//  1. nasub_settlement_bill 补 RateSnapshot 列（AutoMigrate 幂等）——出账
//     时点的折扣快照（JSON：site:channelType:model → 折扣，含面值命中）：
//     重算沿用快照单价（迟到日志只增金额不改单价——折扣编辑不追溯已出
//     账单），快照没有的键（迟到日志里的全新模型）按当前规则并入；空串
//     = 旧数据，重算按当前规则补齐；
//  2. sys_api 9669 登记（POST /nasub/settlements/recompute「重算这一天」
//     ——9668 已被标记结算占用，顺延一号）：管理端修复扳手，幂等全量重
//     算，默认沿用折扣快照、reprice=true 按当前规则重算单价；只能重算已
//     出账的日子（≤ 昨天 UTC）；
//  3. 菜单按钮「结算记录 9651 → 重算这一天 9655」播种（9655 是 sys_menu
//     的下一个空号：9654 已被标记结算占用）；按钮权限键
//     nasub:settlements:recompute；sys_role_menu 授权 admin。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1852000000000NasubSettlementRecompute)
}

const (
	nasubSettlementRecomputeMenu = 9655 // 重算这一天（按钮，结算记录页下）
	nasubSettlementRecomputeApi  = 9669 // sys_api id
)

func _1852000000000NasubSettlementRecompute(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.SettlementBill{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		api := adminmodels.SysApi{
			Id: nasubSettlementRecomputeApi, Handle: "go-admin/app/nasub/apis.Settlements.RecomputeDay",
			Title: "重算这一天", Path: "/api/v1/nasub/settlements/recompute", Type: "SYS", Action: "POST",
		}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}

		// ---- 2. 按钮：「结算记录 9651 → 重算这一天 9655」----
		btn := adminmodels.SysMenu{MenuId: nasubSettlementRecomputeMenu, MenuName: "NaSubSettlementsRecompute",
			Title: "重算这一天", MenuType: "F", ParentId: nasubSettlementsMenu,
			Permission: "nasub:settlements:recompute", Sort: 2, Visible: "0", IsFrame: "1"}
		btn.Paths = "/0/" + strconv.Itoa(nasubAdminOpsDir) + "/" + strconv.Itoa(nasubSettlementsMenu) +
			"/" + strconv.Itoa(nasubSettlementRecomputeMenu)
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", btn.MenuId, &btn); err != nil {
			return err
		}

		// ---- 3. 授权：按钮授 admin（admin 账号豁免 Enforce）----
		var admin adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
			return err // 基础种子必然建 admin 角色；缺角色说明库未初始化
		}
		if err := tx.Exec(
			"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
			admin.RoleId, btn.MenuId, admin.RoleId, btn.MenuId).Error; err != nil {
			return err
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
