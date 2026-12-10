package models

import "go-admin/common/models"

// 推送规则的配置边界：分流是「每 N 条密钥推送一次」的阈值；折扣是结算
// 比例（0~2，0.1 = 一折，1 = 面值，decimal(18,6)），只在模型明细里逐模型
// 配置；模型明细最多 500 个、每个名字 ≤128 字符（与模型目录的名字上限
// 一致）。没进明细的模型按面值正常推送；明细里停用的模型不推送——停用
// 开关接管了原「不推模型」黑名单的职责（该字段已删）。
const (
	SiteRuleSplitMin  = 1
	SiteRuleSplitMax  = 10
	SiteRuleRateMin   = 0
	SiteRuleRateMax   = 2
	SiteRuleModelName = 128
	SiteRuleModelsMax = 500
)

// SitePushRule 是一个站点在某个渠道分类上的推送规则（nasub_site_push_rule）。
// 行按需物化：展示以启用分类目录（nasub_channel_types）为准，目录里没有
// 规则行的分类按默认值显示，保存/启停才落库（uniqueIndex site_id+channel_type）。
// 启用一条 = 同意该分类向此站点推送。分类不可在这里增删（跟着目录走），
// 规则落库后只有启停与字段编辑。
//
// GroupName 是逗号分隔的多个上游分组名，取值来自站点真实分组接口的缓存
// （nasub_site.groups_json）。存文本不做关联表——只是推送时的过滤参数，
// 没有独立生命周期。
type SitePushRule struct {
	models.Model
	SiteId      int    `gorm:"index;uniqueIndex:idx_site_type;comment:站点ID"`
	ChannelType string `gorm:"size:32;uniqueIndex:idx_site_type;comment:渠道分类"` // 渠道分类目录的 value
	GroupName   string `gorm:"size:255;comment:上游分组(逗号分隔)"`                    // 默认 default
	Split       int    `gorm:"default:1;comment:分流:每N把命中密钥合推一条渠道"`                 // 1-10
	// Models 是模型明细：JSON 数组 [{"模型名": 折扣, enabled}]——逐模型折扣
	// 与启停的唯一定义处。enabled = 推送并按 rate 结算；disabled = 不推送
	// （原「不推模型」黑名单由它接管）；不在数组里的模型按面值正常推送。
	// 模型名的形态约束与模型目录一致。
	Models  string `gorm:"comment:模型明细JSON"`
	Enabled bool   `gorm:"default:false;comment:启用"` // 默认禁用：建站 ≠ 同意推送
	models.ModelTime
}

func (*SitePushRule) TableName() string    { return "nasub_site_push_rule" }
func (e *SitePushRule) GetId() interface{} { return e.Id }
