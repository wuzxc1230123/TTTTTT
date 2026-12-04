package dto

import (
	"go-admin/common/dto"
)

// TemplateGetPageReq 模板列表搜索（与站点一致：默认仅启用）。
type TemplateGetPageReq struct {
	dto.Pagination `search:"-"`
	Name           string `form:"name"`        // 名称模糊
	PoolId         int64  `form:"poolId"`      // 站点过滤
	ChannelType    int    `form:"channelType"` // 供应商（渠道类型）过滤
	All            string `form:"all"`         // ""=仅启用（默认），"disabled"=仅禁用，"all"=全部
}

func (m *TemplateGetPageReq) GetNeedSearch() interface{} { return *m }

// TemplateExtra 模板的 new-api 透传基线（对齐 newapi.Extra 子集）：
// 上号时请求 extra 逐字段覆盖模板值，请求缺的字段由模板补底。区域 other
// 按渠道类型换语义（Azure=API 版本、Vertex=部署地区）；密钥格式的
// setting/settings 与随资源的 base_url 仍属上号域，不在模板上。
type TemplateExtra struct {
	Other              string `json:"other"`
	ModelMapping       string `json:"modelMapping"`
	StatusCodeMapping  string `json:"statusCodeMapping"`
	HeaderOverride     string `json:"headerOverride"`
	ParamOverride      string `json:"paramOverride"`
	AutoBan            *bool  `json:"autoBan"`
	Tag                string `json:"tag"`
	OpenAIOrganization string `json:"openaiOrganization"`
	// RpmLimit/RpmRampMinutes 渠道级 RPM 保护的模板基线（分钟 0–60）：
	// 供应商上号未启用时由服务端垫底进渠道 setting。
	RpmLimit       int `json:"rpmLimit"`
	RpmRampMinutes int `json:"rpmRampMinutes"`
}

// TemplateView 模板对外的全部：pool_id 是它唯一的站点，group_name 是从该
// 站点远端 new-api 分组列表里选定的分组（结算折扣按渠道分组配置，见
// dto/channel_groups.go）。group_id/channel_group_name 是绑定的渠道分组
// （类型随分组，channel_type 为落库的派生快照）；extra 是 new-api 透传
// 基线；hasProxy 只报有没有配出口代理，地址不回显。
type TemplateView struct {
	ID              int64          `json:"id"`
	Name            string         `json:"name"`
	GroupId         int            `json:"groupId"`
	ChannelGroupName string        `json:"channelGroupName"`
	ChannelType     int            `json:"channelType"`
	BaseURL         string         `json:"baseUrl"`
	Models          string         `json:"models"`
	GroupName       string         `json:"groupName"`
	PoolId          int64          `json:"poolId"`
	PoolName        string         `json:"poolName"`
	Priority        int            `json:"priority"`
	Weight          int            `json:"weight"`
	Enabled         bool           `json:"enabled"`
	Extra           *TemplateExtra `json:"extra"`
	HasProxy        bool           `json:"hasProxy"`
}

// TemplateControl 增改共用的表单体；站点只能选启用的，渠道分组是模板的
// 类型来源（保存时取分组的类型写进快照；绑定创建后锁定不可换，编辑仅
// 存量未绑定行允许补选一次）。remote 分组从该站点远端 new-api 的分组列表
// 中选择（设计 §4.3）。渠道恒用模板地址（SSRF 口径不变）。结算折扣不落在
// 模板上（按渠道分组配置）。ProxyUrl 不回显：编辑时留空保持原值，
// ProxyClear 才清除（对齐上 Key 工具「地址加密保存，之后不回显」的语义）。
type TemplateControl struct {
	Name     string `json:"name"`
	GroupId  int    `json:"groupId"`
	BaseURL  string `json:"baseUrl"`
	Models   string `json:"models"`
	GroupName string `json:"groupName"`
	PoolId   int64  `json:"poolId"`
	Priority int    `json:"priority"`
	Weight   int    `json:"weight"`
	Extra    *TemplateExtra `json:"extra"`
	ProxyUrl string `json:"proxyUrl"`
	ProxyClear bool `json:"proxyClear"`
}

type TemplateGetReq struct {
	Id int `uri:"id"`
}

type TemplateUpdateReq struct {
	TemplateControl
	Id int `uri:"id"`
}

// TemplateStatusReq 快捷启停（状态开关，参考站点管理）。
type TemplateStatusReq struct {
	Id      int  `uri:"id"`
	Enabled bool `json:"enabled"`
}

type TemplateDeleteReq struct {
	Id int `uri:"id"`
}
