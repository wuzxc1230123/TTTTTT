package models

import (
	"go-admin/common/models"
)

// SettlementItem is one channel's frozen line inside a settlement: which
// channel, its face usage over the settled window, the rate that applied and
// the resulting payable — the trail that lets any payment be traced back to
// the channels it covered. Written by the server at record time; never
// updated. A settlement whose row is fully reversed has its items ignored by
// the per-channel watermark (the covered window re-opens).
type SettlementItem struct {
	models.Model
	SettlementId int     `gorm:"index"`              // 所属结账
	ChannelId    int     `gorm:"index"`              // 渠道（软删后明细仍可回溯）
	ChannelName  string  `gorm:"size:128"`           // 冻结
	TemplateName string  `gorm:"size:128"`           // 冻结
	PoolName     string  `gorm:"size:128"`           // 冻结
	FaceUsd      float64 `gorm:"type:decimal(18,6)"` // 面额消耗（快照口径：水位差 × 单位）
	Rate         float64 `gorm:"type:decimal(18,6)"` // 当时折扣
	PayableUsd   float64 `gorm:"type:decimal(18,6)"` // 应付 = 面额 × 折扣
	WindowStart  int64                               // 结算窗口起点（渠道水位，Unix 秒）
	WindowEnd    int64                               // 窗口终点
	// UsedQuota 是冻结时点的渠道合并用量计数器（home 配额单位，与
	// nasub_channel.cached_used_quota 同口径）：下一次结算的"上次读数"，
	// 剩余结款 = 当前快照 − 本值。快照单调只增，这个差就是水位以来的增量。
	UsedQuota float64 `gorm:"type:decimal(18,6);not null;default:0"`
	models.ControlBy
	models.ModelTime
}

func (*SettlementItem) TableName() string    { return "nasub_settlement_item" }
func (e *SettlementItem) GetId() interface{} { return e.Id }
