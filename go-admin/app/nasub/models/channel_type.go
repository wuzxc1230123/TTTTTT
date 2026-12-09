package models

import (
	"go-admin/common/models"
)

// ChannelType 是一个渠道分类（nasub_channel_types，「配置与运维 · 渠道
// 分类」页维护）。目录驱动的三处消费：模型配置页的左侧菜单与批量添加
// 校验、站点推送规则的行序与默认行、（后续）推送创建渠道时的渠道类型。
// 不做删除——分类被模型名单与站点规则行引用，停用即从各处撤下，历史
// 数据保留可查。
//
// Value 是稳定标识——落库在 nasub_type_models 的 channel_type 与
// nasub_site_push_rule 的 channel_type 上，改名会让存量行悬空，所以创建
// 后锁定；显示名走 Name 列（管理页可改），不进前端 i18n。Sort 决定模型
// 配置页左侧菜单与站点推送规则的行序。
type ChannelType struct {
	models.Model
	Value   string `gorm:"size:32;uniqueIndex;comment:稳定标识"`
	Name    string `gorm:"size:64;comment:显示名"`
	Sort    int    `gorm:"default:0;comment:显示顺序"`
	Enabled bool   `gorm:"default:true;comment:启用"`
	// TypeCode 是 new-api 侧的数字渠道类型码：推送创建渠道（POST /api/
	// channel/ 的 type）取它。0 = 未配置——上传密钥遇到未配置的分类整单
	// 拒绝，由管理员在分类页补码后再传。
	TypeCode int `gorm:"default:0;comment:new-api渠道类型码"`
	models.ControlBy
	models.ModelTime
}

func (*ChannelType) TableName() string    { return "nasub_channel_types" }
func (e *ChannelType) GetId() interface{} { return e.Id }
