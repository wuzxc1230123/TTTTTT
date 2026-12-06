package models

import (
	"go-admin/common/models"
)

// SettleRun is one daily billing round's ledger (nasub_settle_run): the
// worker's round for bill day X runs at most once to completion — the row
// is claimed when the round starts, its CursorId/counts move with every
// committed chunk, and it closes done or failed. HeartbeatAt moves with
// every committed step; the writer lease is the liveness proof (a new
// writer only holds it after the previous one's TTL ran out), so a running
// row always belongs to a dead writer and the next round takes it over and
// resumes from its cursor at once. Rows are never deleted: the history of
// which day's billing ran, how many bills it froze and why it failed is
// what an operator reads when a day's bills are missing.
type SettleRun struct {
	models.Model
	BillDate string `gorm:"size:10;uniqueIndex"` // 账单日（UTC 日期），一天一轮
	Status   string `gorm:"size:16;index"`       // running | done | failed
	// CursorId 是断点游标：已处理到的 nasub_supply.id。重启或失败重试从它
	// 续跑——已提交的分块是定局，没提交的整块重来，账单日唯一索引兜底。
	CursorId int
	// Scanned 是读过的批次数（含有渠道但无增量的）；Created 是落下的账单数；
	// BelowNode 是合计读数低于出账水位的批次数（站点重置读数，不记账）。
	Scanned    int
	Created    int
	BelowNode  int
	FaceUsd    float64 `gorm:"type:decimal(18,6)"`
	PayableUsd float64 `gorm:"type:decimal(18,6)"`
	// Attempts 是这一轮被认领的次数（首次 1，续跑与重试递增）。
	Attempts int
	Error    string `gorm:"size:512"`
	// 时刻均为 Unix 秒，由出账读的那口钟写（不取数据库的 updated_at）：
	// StartedAt 开跑、HeartbeatAt 最后一次推进（残行判定的依据）、FinishedAt
	// 结束（0 = 未结束）。
	StartedAt   int64
	HeartbeatAt int64
	FinishedAt  int64
	models.ModelTime
}

func (*SettleRun) TableName() string    { return "nasub_settle_run" }
func (e *SettleRun) GetId() interface{} { return e.Id }
