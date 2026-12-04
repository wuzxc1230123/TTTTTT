package models

import (
	"go-admin/common/models"
)

// SettleBillChannel is one bill's per-channel consumption breakdown, frozen
// by the daily freeze alongside its batch bill (nasub_settle_bill). The grain
// is (bill, channel): QuotaStart is the channel's reading at its previous
// recorded bill (0 before its first), QuotaEnd the batch's merged reading the
// day this bill froze, FaceUsd that delta priced at the bill's unit — the
// rows of one bill sum to its face. Append-only like the bill itself: a
// re-freeze never rewrites a day, and the chain of per-channel starts and
// ends reads start = previous end. ChannelName/Label are frozen so the trail
// survives renames and soft deletes.
type SettleBillChannel struct {
	models.Model
	BillId      int `gorm:"uniqueIndex:uniq_bill_channel;index"`
	ChannelId   int `gorm:"uniqueIndex:uniq_bill_channel;index"` // nasub_channel.id（软删后行仍在，名字已冻结）
	ChannelName string `gorm:"size:128"`
	Label       string `gorm:"size:64"`
	QuotaStart  float64 `gorm:"type:decimal(18,6);not null;default:0"`
	QuotaEnd    float64 `gorm:"type:decimal(18,6);not null;default:0"`
	FaceUsd     float64 `gorm:"type:decimal(18,6)"`
	models.ControlBy
	models.ModelTime
}

func (*SettleBillChannel) TableName() string    { return "nasub_settle_bill_channel" }
func (e *SettleBillChannel) GetId() interface{} { return e.Id }
