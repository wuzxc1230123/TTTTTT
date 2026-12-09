package models

import (
	"go-admin/common/models"
)

// ModelConfig 是一条「渠道分类 → 可选模型」的目录行（nasub_type_models，
// 「配置与运维 · 模型配置」页维护）：一行 = 某个渠道分类下的一名可选模型。
// 作用是给上号等场景提示哪些渠道分类可以选哪些模型；Enabled 是选用开关，
// 停用即从可选名单里撤下，不删行——误加的模型停用即可，目录不做删除。
//
// ChannelType 是渠道分类目录（nasub_channel_types）的稳定标识 value：
// 合法取值在运行时由目录决定（启用分类才收），不再有编译期白名单。
type ModelConfig struct {
	models.Model
	ChannelType string `gorm:"size:32;uniqueIndex:idx_type_model;comment:渠道分类"`              // 渠道分类目录的 value
	Name        string `gorm:"column:model;size:128;uniqueIndex:idx_type_model;comment:模型名"` // 模型名（列名沿用旧目录的 model）；一名模型在本分类内唯一
	Enabled     bool   `gorm:"default:true;comment:启用"`                                      // 停用即撤出可选名单
	models.ControlBy
	models.ModelTime
}

func (*ModelConfig) TableName() string    { return "nasub_type_models" }
func (e *ModelConfig) GetId() interface{} { return e.Id }
