package models

import (
	"go-admin/common/models"
)

// ChannelGroup 是「渠道分组」：一个渠道类型的具名配置单元——结算折扣、
// 可用模型范围与启停都按分组配。一个类型可挂**多个**分组（多套命名口径，
// 模板绑分组即选口径；ChannelType 建普通索引）。未绑定分组的模板/渠道：
// 折扣面价 1、模板可选模型按类型白名单；已绑定且启用的分组：折扣按分组
// （应付 = 面额消耗 × 折扣，1 = 面额），特殊折扣申请（nasub_rate_apply，
// 按分组）仍覆盖分组折扣——解析见 service/channels 的 EffectiveRates。
type ChannelGroup struct {
	models.Model
	Name string `gorm:"size:40;uniqueIndex"` // 分组名（管理员自定义）
	// ChannelType 是本分组的渠道类型（new-api 渠道号，见
	// AllowedChannelTypes）。一个类型可挂多个分组（多套口径并存），模板
	// 绑定其一即定类型与口径。
	ChannelType int     `gorm:"index"`
	SettleRate  float64 `gorm:"type:decimal(18,6);default:1"` // 分组结算折扣
	// Models 是分组的可用模型范围（逗号分隔，同 Template.Models /
	// TypeModels.Models 的形状）。**替代**类型白名单：该类型下模板的可用
	// 模型按本范围校验（checkTypeModels）；保存校验必选非空（「不限制」
	// 已下线），类型白名单（nasub_type_models）只对未入组类型生效。
	Models string `gorm:"type:text"`
	// Enabled=false 时整组停用：视同未分组（折扣面价 1、模板可选模型按
	// 类型白名单），配置保留、重新启用即恢复；停用组不再进上号表单的分组
	// 级联（Types() 行带 group_enabled，前端过滤；提交侧 enabled 校验兜底）。
	Enabled bool
	models.ControlBy
	models.ModelTime
}

func (*ChannelGroup) TableName() string    { return "nasub_channel_group" }
func (e *ChannelGroup) GetId() interface{} { return e.Id }
