package models

import (
	"go-admin/common/models"
)

// TypeRate is the retired per-channel-type default settle rate
//（原「折扣模板」页，已由渠道分组 models.ChannelGroup 取代）。
// 仅历史迁移 1801200000000 仍引用本结构做 AutoMigrate，勿删；
// 表 nasub_type_rates 已由 1801600000000 迁移删除。
type TypeRate struct {
	models.Model
	ChannelType int     `gorm:"uniqueIndex"`                  // new-api 渠道号，见 AllowedChannelTypes
	SettleRate  float64 `gorm:"type:decimal(18,6);default:1"` // 默认结算折扣（应付 = 面额消耗 × 折扣；1 = 面额）
	models.ControlBy
	models.ModelTime
}

func (*TypeRate) TableName() string    { return "nasub_type_rates" }
func (e *TypeRate) GetId() interface{} { return e.Id }
