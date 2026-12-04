package models

import (
	"go-admin/common/models"
)

// BillCheck is one disabled channel whose bill still needs watching. A
// channel's used_quota on the pool stops moving the moment it is disabled,
// but the last minutes of spend reach the site's ledger late (the relay
// batch-writes every few seconds and the management reads sit behind a
// ~60s cache), so the final figure is not knowable at disable time. The
// refresh loop registers every channel it sees flip to disabled — its own
// writes register at once — and re-reads the log-stat sum (the same source
// the bill page shows) every couple of minutes until the figure holds
// steady for a read or the watch window (20 minutes) runs out. The
// settlement reads the snapshot columns, so this is what keeps a disabled
// channel's final number consistent instead of days-stale.
type BillCheck struct {
	models.Model
	ChannelId int   `gorm:"uniqueIndex:uk_nasub_bill_check_channel"` // 本地渠道 id（唯一键，防止并发重复建行）
	PoolId    int64 `gorm:"index:idx_nasub_bill_check_pool_due,priority:1"` // 投放站点
	NewApiId  int                                                            // 站点渠道 id
	// FirstSeen 是发现转禁用的时刻（Unix 秒）；Until 是核对窗口硬截止
	// （默认 +20 分钟）：之后的剩余差异等每日全量对账，不再盯。
	FirstSeen int64
	Until     int64
	// DueAt 是下一次核对的时刻；Done 表示账单已稳定（相邻两次读数相同）
	// 或窗口用尽，行保留作审计，不再调度。
	DueAt      int64  `gorm:"index:idx_nasub_bill_check_pool_due,priority:3"`
	LastQuota  int64  // 最近一次 log-stat 读数（站点原单位）
	StableRead int    // 连续相同读数次数（≥2 即稳定）
	Done       bool   `gorm:"index:idx_nasub_bill_check_pool_due,priority:2"`
	Reason     string `gorm:"size:16"` // disabled | deleted（点读时已不在站点的记 deleted，读数封存）
	TargetName string `gorm:"size:128"`
	models.ControlBy
	models.ModelTime
}

func (*BillCheck) TableName() string    { return "nasub_bill_check" }
func (e *BillCheck) GetId() interface{} { return e.Id }
