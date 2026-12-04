package models

import (
	"go-admin/common/models"
)

// TemplateExtra is the template's new-api passthrough baseline: fields the
// channel types understand, merged under the submission's own extra (the
// caller's value wins, the template fills what the caller left out). json
// tags match newapi.Extra's on purpose so the merge is a field copy; the
// key-format settings and the per-resource base_url stay submission-side,
// so they are deliberately absent here.
type TemplateExtra struct {
	Other              string `json:"other,omitempty"`
	ModelMapping       string `json:"model_mapping,omitempty"`
	StatusCodeMapping  string `json:"status_code_mapping,omitempty"`
	HeaderOverride     string `json:"header_override,omitempty"`
	ParamOverride      string `json:"param_override,omitempty"`
	AutoBan            *int   `json:"auto_ban,omitempty"`
	Tag                string `json:"tag,omitempty"`
	OpenAIOrganization string `json:"openai_organization,omitempty"`
	// RpmLimit/RpmRampMinutes 是渠道级 RPM 保护的模板基线（供应商未启用时
	// 垫底）。键名对齐 new-api ChannelSettings 的 setting 键，但它们不进
	// extra——由服务端组合进渠道 setting（relaykit dto），模板层只存基线。
	RpmLimit       int `json:"rpm_limit,omitempty"`
	RpmRampMinutes int `json:"rpm_ramp_minutes,omitempty"`
}

// Template is what a supplier picks to submit a channel: the bound channel
// group（渠道分组，nasub_channel_group——分组唯一持有类型，绑分组即定类型）、
// the model set they may narrow, and the one pool the channel is pushed to.
// GroupName is the remote group picked from the pool's new-api list
// (设计 B3：一个模板对应一个站点，分组随站点选择）。
type Template struct {
	models.Model
	Name string `gorm:"size:128;uniqueIndex"`
	// GroupId 是绑定的渠道分组（nasub_channel_group.id），0 = 未绑定（存量
	// 行，迁移只回填类型已有分组的）。绑定创建后锁定不可换（换绑须新建，
	// 同站点的 B3 口径）；类型与模型口径随分组。
	GroupId int `gorm:"index"`
	// ChannelType 是派生快照：保存时取所绑分组的类型写死在此（分组改类型
	// 时由 service/channel_groups 的 Update 级联刷新，删组解绑不动快照）。
	// 推送、结算、/nasub/channel-types 都读这列，不必反查分组。
	ChannelType int
	BaseUrl     string `gorm:"size:255"`
	Models      string `gorm:"type:text"` // new-api's comma-separated model list
	GroupName   string `gorm:"size:128"`
	PoolId      int64  `gorm:"index"` // 一个模板对应一个站点
	Priority    int
	Weight      int
	Enabled     bool
	// Extra 是上 new-api 的透传基线（见 TemplateExtra）；ProxySealed 是
	// secret.Box 加密的 socks5:// 出口地址，创建/测试该模板渠道时作为
	// HTTP 出口——快照进渠道 Spec，模板后续修改不影响已建渠道。
	Extra       *TemplateExtra `gorm:"serializer:json;type:json"`
	ProxySealed []byte         `gorm:"type:blob"`
	// 结算折扣不落在模板上：模板的类型入组后按「渠道分组」页的分组折扣计
	//（nasub_channel_group，service/channel_groups.go），特殊折扣申请按类型覆盖
	// ——生效价解析见 service/channels 的 EffectiveRates。旧 settle_rate
	// 列由迁移删除（对账单与签字冻结当时折扣，历史账不受影响）。
	models.ControlBy
	models.ModelTime
}

func (*Template) TableName() string   { return "nasub_template" }
func (e *Template) GetId() interface{} { return e.Id }

// AllowedChannelTypes 是模板可选的供应商白名单：大厂官方渠道（国外大厂）。
// 对应 new-api 渠道号 OpenAI=1、Azure=3、Anthropic=14、OpenRouter=20、
// Gemini=24、AWS=33、VertexAI=41（Zhipu GLM=26 已下线，见
// 1798500000000_nasub_drop_glm 清理迁移）。
// 校验（service）与存量迁移（cmd/migrate）共用这一份，
// 别处不要另抄一份号段。
var AllowedChannelTypes = []int{1, 3, 14, 20, 24, 33, 41}
