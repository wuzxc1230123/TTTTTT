package models

import "go-admin/common/models"

// 结算单的子母两张表：一次「结算」动作落一张母表（nasub_settlement_order）
// + 一批子表明细（nasub_settlement_order_item）。账单（nasub_settlement_
// bill）只承载消耗（用量与逐模型折扣）；钱的故事全部在结算单上——汇率、
// 结算金额、备注只存这里。母表金额是 decimal(18,6) 六位小数量化；结算金额
// 的计算口径 = 汇率 × Σ(用量 × 折扣)（逐模型算再求和，与子表 Σ 一致），最
// 终落库值可被手改覆盖（抹零、减免、议价）。
//
// 结算单与账单的关联本体在账单侧：nasub_settlement_bill.settlement_id 指
// 向结算单（0 = 未结算）。「这张结算单结的是哪几天的账」由该列反查——
// 母表不重复存关联表（账单与结算单 1:N 且账单至多入一单，一列即全量）。
//
// 结算后的账单重算只改用量不改归属：结算单是落单那刻的财务事实快照（子
// 表用量/折扣从当时的账单明细聚合而来），重算改写账单不追改结算单；纠错
// 走母表的汇率/结算金额修改（UpdateOrder），不回滚账单关联。
type SettlementOrder struct {
	models.Model
	SupplierUserId int `gorm:"index;comment:供应商用户ID"`
	// SettledThrough 是本次结算覆盖的最大账单日（含，2006-01-02 UTC）——
	// 展示口径「结算到哪天」，不是可推进的锚点：早于它的未结账单仍可另行
	// 结算（勾选是任选集合，不要求连续区间）。
	SettledThrough string `gorm:"size:10;comment:结算到哪天(覆盖账单最大日,含)"`
	// BillCount 是本次结算覆盖的账单张数（勾选了几天的账）。
	BillCount int `gorm:"comment:覆盖账单数"`
	// SettledUsage 是覆盖账单的用量合计快照（美元，Σ bill.usage_usd）。
	SettledUsage float64 `gorm:"type:decimal(18,6);comment:结算用量快照(美元)"`
	// ExchangeRate 是本次结算的汇率（美元 → 结算金额的折算系数）。结算时
	// 填、结算后可改（改时子表金额随之重算）。
	ExchangeRate float64 `gorm:"type:decimal(18,6);comment:汇率"`
	// Amount 是最终结算金额（= 汇率 × 用量 × 折扣 的计算值，可手改覆盖；
	// 与子表 Σ金额 的差即人工调整的部分）。
	Amount float64 `gorm:"type:decimal(18,6);comment:结算金额(最终,可改)"`
	// Remark 是本次结算的备注（经手人手填，512 上限）。
	Remark string `gorm:"size:512;comment:备注"`
	// CreatedBy 是操作者（sys_user.user_id），展示名由查询 join 解析。
	CreatedBy int `gorm:"comment:操作者用户ID"`
	// CreatedAt 是结算时间（unix 秒）。
	CreatedAt int64 `gorm:"comment:结算时间(unix秒)"`
	models.ModelTime
}

func (*SettlementOrder) TableName() string    { return "nasub_settlement_order" }
func (e *SettlementOrder) GetId() interface{} { return e.Id }

// SettlementOrderItem 是结算单的子表明细（nasub_settlement_order_item）：
// 本次结算在某模型上的用量、折扣与结算金额。行在结算时从覆盖账单的逐模型
// 明细聚合（Σ用量、加权有效折扣）快照而来，随母表成批写入；母表汇率被修
// 改时金额按新汇率重算（用量与折扣是账单事实，不动）。没有独立生命周期。
type SettlementOrderItem struct {
	models.Model
	OrderId int `gorm:"index;comment:结算单ID"`
	// ModelName 与请求日志/账单明细同宽（128），聚合键。
	ModelName string `gorm:"size:128;comment:模型名"`
	// UsageUsd 是该模型的用量快照（美元，Σ 覆盖账单的该模型用量）。
	UsageUsd float64 `gorm:"type:decimal(18,6);comment:用量(美元)"`
	// Rate 是该模型的加权有效折扣快照（Σ用量×折扣 ÷ Σ用量）。
	Rate float64 `gorm:"type:decimal(18,6);comment:加权有效折扣"`
	// Amount 是该模型的结算金额（汇率 × 用量 × 折扣，汇率改时重算）。
	Amount float64 `gorm:"type:decimal(18,6);comment:结算金额"`
	models.ModelTime
}

func (*SettlementOrderItem) TableName() string    { return "nasub_settlement_order_item" }
func (e *SettlementOrderItem) GetId() interface{} { return e.Id }
