package models

import (
	"go-admin/common/models"
)

// Template is what a supplier picks to submit a channel: the channel type,
// the model set they may narrow, and the one pool the channel is pushed to.
// GroupName is the remote group picked from the pool's new-api list
// (设计 B3：一个模板对应一个号池，分组随号池选择)。
type Template struct {
	models.Model
	Name        string `gorm:"size:128;uniqueIndex"`
	ChannelType int
	BaseUrl     string `gorm:"size:255"`
	Models      string `gorm:"type:text"` // new-api's comma-separated model list
	GroupName   string `gorm:"size:128"`
	PoolId      int64  `gorm:"index"` // 一个模板对应一个号池
	Priority    int
	Weight      int
	Enabled     bool
	// SettleRate 结算折扣（应付 = 面额消耗 × 折扣）：面额是唯一事实源
	// （日志口径永不改写），折扣只在其上做出账口径——对账单与签字都会
	// 冻结当时的折扣，所以改折扣只影响下一张账，不会重写历史账。
	SettleRate     float64 `gorm:"type:decimal(18,6);default:1"`
	models.ControlBy
	models.ModelTime
}

func (*Template) TableName() string   { return "nasub_template" }
func (e *Template) GetId() interface{} { return e.Id }
