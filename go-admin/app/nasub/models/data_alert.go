package models

import (
	"encoding/json"

	"go-admin/common/models"
)

// DataAlert is one money-value regression the periodic sync caught: a
// channel's used quota or a pool's quota-per-unit came back lower than the
// last snapshot. Usage only ever grows (refunds aside) and the unit only
// changes by operator action, so a shrink means the far side or the sync
// itself has a data problem — recorded here for someone to look at.
//
// One open row per (kind, target): repeated shrinks bump Count and keep the
// worst floor in NewValue; a later read at or above the baseline closes the
// row (Recovered) so the history stays without piling up.
type DataAlert struct {
	models.Model
	Kind     string `gorm:"size:32;index:idx_nasub_alert_open,priority:1"` // used_quota_drop | quota_per_unit_drop
	Target   string `gorm:"size:16"`                                       // channel | pool
	TargetId int64  `gorm:"index"`                                         // 渠道本地 id / 站点 id
	PoolId   int64  // 渠道预警：lead 投放所在站点
	NewApiId int    // 渠道预警：远端渠道 id
	// 金额均为主站配额单位（quota），decimal(18,6) 同快照列。OldValue 是首次
	// 发现时的基线；open 期间 NewValue 取最低、DropValue 取最大落差。
	OldValue    float64 `gorm:"type:decimal(18,6)"`
	NewValue    float64 `gorm:"type:decimal(18,6)"`
	DropValue   float64 `gorm:"type:decimal(18,6)"`
	Count       int
	FirstSeen   int64 // Unix 秒
	LastSeen    int64
	Recovered   bool `gorm:"index:idx_nasub_alert_open,priority:2"`
	RecoveredAt int64
	TargetName  string          `gorm:"size:128"` // 冻结展示名（渠道推送名 / 站点名）
	Detail      json.RawMessage `gorm:"type:json"`
	models.ControlBy
	models.ModelTime
}

func (*DataAlert) TableName() string    { return "nasub_data_alert" }
func (e *DataAlert) GetId() interface{} { return e.Id }
