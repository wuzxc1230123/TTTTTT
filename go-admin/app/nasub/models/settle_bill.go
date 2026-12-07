package models

import (
	"go-admin/common/models"
)

// SettleBill is the daily settlement record the worker freezes at UTC 00:05.
// The grain is the 上传批次 (渠道主表 nasub_supply): one row per batch per
// bill day holding the counter increment the batch earned since its previous
// bill, priced at its effective rate AT RECORD TIME. Status starts at
// unsettled; the admin's settle action flips the picked rows to settled and
// points them at the payment row.
//
// The watermark lives on the batch row (nasub_supply.BilledQuota): each
// bill's QuotaStart is that reading when it was frozen and QuotaEnd the
// batch's merged counter, so the chain of rows reads start = previous end,
// and pending is the sum of the unsettled rows — nothing is recomputed on
// the fly.
//
// Legacy rows (SupplyId 0, written before the batch grain) keep the channel
// columns (ChannelId / ChannelName / Template* / Pool*) as read-only history:
// a settled one stays the trail of its payment, the unsettled ones were
// rolled into a batch bill at the cutover (BillRolled, RolledTo naming it).
type SettleBill struct {
	models.Model
	OwnerUserId int    `gorm:"index;index:idx_bill_owner_status,priority:1"` // 批次归属供应商（冗余，汇总按人聚合）
	SupplyId    int    `gorm:"uniqueIndex:uniq_supply_date"`                 // 渠道主表 nasub_supply.id；0 = 存量渠道口径行
	BillDate    string `gorm:"size:10;uniqueIndex:uniq_supply_date"`         // 账单日（UTC 日期 2006-01-02）
	// 冻结标签（批次改名/换组后账单仍可回溯）。
	SupplyLabel  string  `gorm:"size:128"`
	Type         int     // 渠道分类
	GroupId      int64   // 结算折扣所依的渠道分组
	GroupName    string  `gorm:"size:128"`
	ChannelCount int     // 出账时批次下的渠道数（含软删）
	QuotaStart   float64 `gorm:"type:decimal(18,6);not null;default:0"` // 期初：出账时批次的已出账读数
	QuotaEnd     float64 `gorm:"type:decimal(18,6);not null;default:0"` // 期末：批次合计读数
	// QuotaStartStr 是水位 CAS 的精确参数（不入库）：DECIMAL 列经 float64 读
	// 取在高位有效数字（quota ≳16 位）下丢末位，等值比较从此处回不去——冻结
	// 时把 billed_quota 以 CAST(... AS CHAR) 带出，CAS 用 CAST(? AS DECIMAL)
	// 与列逐位比较，浮点不再参与等值判断。空则按 QuotaStart 六位小数回退
	// （测试直填浮点的场景）。
	QuotaStartStr string `gorm:"-"`
	WindowStart  int64   // 窗口起点（上次出账时刻，Unix 秒；首次为 0）
	WindowEnd    int64   // 窗口终点（出账时刻，Unix 秒）
	FaceUsd      float64 `gorm:"type:decimal(18,6)"` // 面额 = (end−start) × 单位
	Rate         float64 `gorm:"type:decimal(18,6)"` // 记账时点的生效折扣
	PayableUsd   float64 `gorm:"type:decimal(18,6)"` // 应付 = 面额 × 折扣
	// RatePending：冻结时点该分组的归属人或其总代有待审批的折扣申请——本张
	// 账单按现价冻结，审批通过后自下一张账起才变化。标记给结算弹窗：供应商
	// 核对时知道「这张的折扣会变」，而不是把旧价当成定论。
	RatePending bool
	Status       int     `gorm:"index:idx_bill_owner_status,priority:2"`
	SettlementId int     `gorm:"index"` // 结算后指向 nasub_settlement.id
	SettledAt    *int64  // 置为已结算的时刻（Unix 秒）
	RunId        int     `gorm:"index"` // 生成它的出账运行（nasub_settle_run.id）
	// ---- 存量渠道口径：只读历史，批次账单不写 ----
	ChannelId    int    `gorm:"index:idx_bill_channel_date,priority:1"`
	ChannelName  string `gorm:"size:128"`
	TemplateId   *int64 `gorm:"index"`
	TemplateName string `gorm:"size:128"`
	PoolId       int64  `gorm:"index"`
	PoolName     string `gorm:"size:128"`
	// RolledTo：Status 为「已结转」时指向存量渠道账单并入的那条批次账单。
	RolledTo int
	models.ControlBy
	models.ModelTime
}

// Settle-bill states.
const (
	BillUnsettled = 1 // 未结算：等待管理员勾选结算
	BillSettled   = 2 // 已结算：SettlementId 指向结账流水
	BillRolled    = 3 // 已结转：存量渠道口径账单并入批次账单（RolledTo）
)

// Settle-run states (models.SettleRun.Status).
const (
	RunRunning = "running"
	RunDone    = "done"
	RunFailed  = "failed"
)

func (*SettleBill) TableName() string    { return "nasub_settle_bill" }
func (e *SettleBill) GetId() interface{} { return e.Id }
