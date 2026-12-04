package models

import (
	"go-admin/common/models"
)

// SettleBill is the daily settlement record the worker freezes at UTC 00:05:
// one row per channel per day holding the counter increment it earned
// yesterday, priced at its effective rate AT RECORD TIME. Status starts at
// unsettled; the admin's settle action flips the picked rows to settled and
// points them at the payment row. The chain of rows IS the watermark now —
// each bill's QuotaStart is the previous bill's QuotaEnd (or, at the cutover,
// the legacy settlement watermark) — so pending is the sum of the unsettled
// rows and nothing else is recomputed on the fly.
type SettleBill struct {
	models.Model
	OwnerUserId int    `gorm:"index"` // 渠道归属供应商（冗余，汇总按人聚合）
	ChannelId   int    `gorm:"uniqueIndex:uniq_bill_date"`
	BillDate    string `gorm:"size:10;uniqueIndex:uniq_bill_date"` // UTC 日期（2006-01-02）
	// 冻结标签（渠道软删后账单仍可回溯，仿 settlement_item）。
	ChannelName  string `gorm:"size:128"`
	TemplateId   *int64 `gorm:"index"`
	TemplateName string `gorm:"size:128"`
	PoolId       int64  `gorm:"index"`
	PoolName     string `gorm:"size:128"`
	QuotaStart   float64 `gorm:"type:decimal(18,6);not null;default:0"` // 期初计数器读数
	QuotaEnd     float64 `gorm:"type:decimal(18,6);not null;default:0"` // 期末计数器读数
	WindowStart  int64   // 窗口起点（上一节点时刻，Unix 秒）
	WindowEnd    int64   // 窗口终点（记账时刻，Unix 秒）
	FaceUsd      float64 `gorm:"type:decimal(18,6)"` // 面额 = (end−start) × 单位
	Rate         float64 `gorm:"type:decimal(18,6)"` // 记账时点的生效折扣
	PayableUsd   float64 `gorm:"type:decimal(18,6)"` // 应付 = 面额 × 折扣
	Status       int     ``                          // 1 未结算 / 2 已结算
	SettlementId int     ``                          // 结算后指向 nasub_settlement.id
	SettledAt    *int64  // 置为已结算的时刻（Unix 秒）
	models.ControlBy
	models.ModelTime
}

// Settle-bill states.
const (
	BillUnsettled = 1 // 未结算：等待管理员勾选结算
	BillSettled   = 2 // 已结算：SettlementId 指向结账流水
)

func (*SettleBill) TableName() string    { return "nasub_settle_bill" }
func (e *SettleBill) GetId() interface{} { return e.Id }
