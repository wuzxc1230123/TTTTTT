package models

import (
	"go-admin/common/models"
)

// TypeModels is the per-supplier-type model whitelist: one row per channel
// type (供应商类型), listing the models a template of that type may pick
// from（模板表单的可选项，配置页为母子表：左类型右模型）。Models is
// comma-separated, the same shape Template.Models carries. An absent row —
// or an empty one — means the type is unrestricted: templates of that type
// keep free-text models（存量模板兼容，不回填清洗）。
type TypeModels struct {
	models.Model
	ChannelType int    `gorm:"uniqueIndex"` // new-api 渠道号，见 AllowedChannelTypes
	Models      string `gorm:"type:text"`   // 逗号分隔的模型清单
	models.ControlBy
	models.ModelTime
}

func (*TypeModels) TableName() string    { return "nasub_type_models" }
func (e *TypeModels) GetId() interface{} { return e.Id }
