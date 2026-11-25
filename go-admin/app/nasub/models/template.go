package models

import (
	"go-admin/common/models"
)

// Template is what a supplier picks to submit a channel: the channel type,
// the model set they may narrow, and the one pool the channel is pushed to.
// GroupName is the remote group picked from the pool's new-api list
// (设计 B3：一个模板对应一个站点，分组随站点选择)。
type Template struct {
	models.Model
	Name        string `gorm:"size:128;uniqueIndex"`
	ChannelType int
	BaseUrl     string `gorm:"size:255"`
	Models      string `gorm:"type:text"` // new-api's comma-separated model list
	GroupName   string `gorm:"size:128"`
	PoolId      int64  `gorm:"index"` // 一个模板对应一个站点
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

// AllowedChannelTypes 是模板可选的供应商白名单：大厂官方渠道（国外大厂
// + 智谱）。对应 new-api 渠道号 OpenAI=1、Azure=3、Anthropic=14、
// OpenRouter=20、Gemini=24、Zhipu GLM v4=26、AWS=33、VertexAI=41。
// 校验（service）与存量迁移（cmd/migrate）共用这一份，
// 别处不要另抄一份号段。
var AllowedChannelTypes = []int{1, 3, 14, 20, 24, 26, 33, 41}
