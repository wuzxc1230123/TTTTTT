package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 结算三口径（本次 / 距上次结算 / 累计总）与管理端「标记结算」上线，三件
// 事一次做全：
//
//  1. nasub_settlement_mark 建表（AutoMigrate 幂等）——供应商的「结算到
//     哪天」锚点：管理端把 (上一锚点, settled_through] 区间的账单标记为已
//     结清，落锚时快照该区间的用量/金额合计（「上次结算消耗多少刀」）；
//     此后账单清单的「距上次结算」从锚点之后起算，三口径由清单查询实时
//     聚合（不写死进行内——账单重算改写后数字跟着对，冻结旧账单也正确）；
//  2. sys_api 9668 登记（POST /nasub/settlements/mark——9667 已被渠道启
//     停占用，顺延一号）；
//  3. 菜单按钮「结算记录 9651 → 标记结算 9654」播种（9654 是 sys_menu 的
//     下一个空号：9653 已被渠道启停占用；按钮权限键
//     nasub:settlements:mark）；sys_role_menu 授权 admin。
//
// 这是结算面第一个写操作：路由组由此挂 Audit（此前只读不挂的约定随本迁
// 移解除，见 router/settlements.go）。
//
// 历史锚点已于 1854000000000 退役（结算单 nasub_settlement_order 接棒，
// 表被删、端点/按钮退场）：models.SettlementMark 已从运行时模型里删除，
// 这里用文件内 legacy 快照结构顶上——已跑过本迁移的库有版本行直接跳过，
// 新库建表后立刻被 1854000000000 删掉，两头都对（与 legacyChannelSettleRate
// 同款口径）。
//
// 幂等：AutoMigrate、upsert、NOT EXISTS 授权。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1851000000000NasubSettlementMark)
}

// legacySettlementMark 是 1851000000000 时点的 SettlementMark 快照（字段与
// gorm tag 原样拷贝），只为让历史迁移继续编译与建表。
type legacySettlementMark struct {
	common.Model
	SupplierUserId int    `gorm:"uniqueIndex;comment:供应商用户ID"`
	SettledThrough string `gorm:"size:10;comment:结算到哪天(含,2006-01-02 UTC)"`
	SettledUsage   float64 `gorm:"type:decimal(18,6);comment:结算区间用量快照"`
	SettledAmount  float64 `gorm:"type:decimal(18,6);comment:结算区间金额快照"`
	MarkedBy       int    `gorm:"comment:操作者用户ID"`
	MarkedAt       int64  `gorm:"comment:标记时间(unix秒)"`
	common.ModelTime
}

func (*legacySettlementMark) TableName() string    { return "nasub_settlement_mark" }
func (e *legacySettlementMark) GetId() interface{} { return e.Id }

const (
	nasubSettlementMarkMenu = 9654 // 标记结算（按钮，结算记录页下）
	nasubSettlementMarkApi  = 9668 // sys_api id
)

func _1851000000000NasubSettlementMark(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&legacySettlementMark{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		api := adminmodels.SysApi{
			Id: nasubSettlementMarkApi, Handle: "go-admin/app/nasub/apis.Settlements.MarkSettled",
			Title: "标记结算", Path: "/api/v1/nasub/settlements/mark", Type: "SYS", Action: "POST",
		}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}

		// ---- 2. 按钮：「结算记录 9651 → 标记结算 9654」----
		page := adminmodels.SysMenu{MenuId: nasubSettlementMarkMenu, MenuName: "NaSubSettlementsMark",
			Title: "标记结算", MenuType: "F", ParentId: nasubSettlementsMenu,
			Permission: "nasub:settlements:mark", Sort: 1, Visible: "0", IsFrame: "1"}
		page.Paths = "/0/" + strconv.Itoa(nasubAdminOpsDir) + "/" + strconv.Itoa(nasubSettlementsMenu) +
			"/" + strconv.Itoa(nasubSettlementMarkMenu)
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}

		// ---- 3. 授权：按钮授 admin（admin 账号豁免 Enforce）----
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
