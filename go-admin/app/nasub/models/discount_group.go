package models

import "go-admin/common/models"

// 折扣分组的字段边界：名字与站点名同宽（64）；模型名与模型目录同名宽
// （128）；折扣是结算比例（0~99，0.1 = 一折，1 = 面值，decimal(18,6)，比
// 站点推送规则的 0~2 放得宽，容得下高溢价）；一组的折扣项上限 500（覆盖
// 目录绰绰有余）。
const (
	DiscountGroupNameMax  = 64
	DiscountGroupModelMax = 128
	DiscountGroupItemsMax = 500
	DiscountGroupRateMin  = 0
	DiscountGroupRateMax  = 99
	// DiscountGroupNumberMin/Max 是优先级与权重的共用界：两个字段都是仅登记
	// 展示的备注性整数（不参与排序与选用），界放宽到四位数即可。
	DiscountGroupNumberMin = 0
	DiscountGroupNumberMax = 9999
)

// DiscountGroup 是一个折扣分组（nasub_discount_group，「配置与运维 · 折扣
// 分组」页）：命名的逐模型折扣目录——组下每 (渠道类型, 模型) 至多一项，
// 没设折扣的模型不在组内（明细视图里与模型目录并集后以「无折扣」示人）。
// Enabled 是选用开关，停用即整组退出选用范围，不删行。Priority 与 Weight
// 是备注性数值（仅登记展示，不参与排序与选用），留给运营侧手工标注。
type DiscountGroup struct {
	models.Model
	Name        string `gorm:"size:64;uniqueIndex;comment:分组名称"` // 一名分组全局唯一
	Enabled     bool   `gorm:"default:true;comment:启用"`
	Priority    int    `gorm:"default:0;comment:优先级"` // 备注性数值，仅登记展示
	Weight      int    `gorm:"default:0;comment:权重"`   // 备注性数值，仅登记展示
	UpdatedName string `gorm:"size:64;comment:最近修改人"` // 写路径随手冗余，免 join sys_user
	models.ControlBy
	models.ModelTime
}

func (*DiscountGroup) TableName() string    { return "nasub_discount_group" }
func (e *DiscountGroup) GetId() interface{} { return e.Id }

// DiscountGroupItem 是折扣分组里的一条折扣（nasub_discount_group_item）：
// 某分组下某渠道类型的某把模型的折扣值。整批替换式保存（后保存者为准），
// 没有独立生命周期——行跟着「保存」按钮成批进退。
type DiscountGroupItem struct {
	models.Model
	GroupId     int     `gorm:"index;uniqueIndex:idx_group_type_model;comment:分组ID"`
	ChannelType string  `gorm:"size:32;uniqueIndex:idx_group_type_model;comment:渠道类型"`              // 渠道分类目录的 value
	Name        string  `gorm:"column:model;size:128;uniqueIndex:idx_group_type_model;comment:模型名"` // 列名沿用模型目录的 model
	Rate        float64 `gorm:"type:decimal(18,6);comment:折扣(0~99,0.1=一折,1=面值)"`
	models.ModelTime
}

func (*DiscountGroupItem) TableName() string    { return "nasub_discount_group_item" }
func (e *DiscountGroupItem) GetId() interface{} { return e.Id }
