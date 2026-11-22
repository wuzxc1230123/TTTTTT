package dto

import (
	"go-admin/common/dto"
)

// TemplateGetPageReq 模板列表搜索（与号池一致：默认仅启用）。
type TemplateGetPageReq struct {
	dto.Pagination `search:"-"`
	Name           string `form:"name"`           // 名称模糊
	PoolId         int64  `form:"poolId"`         // 号池过滤
	ChannelType    int    `form:"channelType"`    // 供应商（渠道类型）过滤
	All            string `form:"all"`            // ""=仅启用（默认），"disabled"=仅禁用，"all"=全部
}

func (m *TemplateGetPageReq) GetNeedSearch() interface{} { return *m }

// TemplateView 模板对外的全部：pool_id 是它唯一的号池，group_name 是从该
// 号池远端 new-api 分组列表里选定的分组；settleRate 为结算折扣（应付 =
// 面额消耗 × 折扣，1 = 按面额）。
type TemplateView struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	ChannelType int     `json:"channelType"`
	BaseURL     string  `json:"baseUrl"`
	Models      string  `json:"models"`
	GroupName   string  `json:"groupName"`
	PoolId      int64   `json:"poolId"`
	PoolName    string  `json:"poolName"`
	Priority    int     `json:"priority"`
	Weight      int     `json:"weight"`
	SettleRate  float64 `json:"settleRate"`
	Enabled     bool    `json:"enabled"`
}

// TemplateControl 增改共用的表单体；号池只能选启用的，分组从该号池远端
// new-api 的分组列表中选择（设计 §4.3）。测试模型、extra、允许自定义地址
// 已从产品移除：测试模型自动取所选第一个模型，渠道恒用模板地址。
// SettleRate 缺省（0）按 1 处理：旧调用方不带该字段即面额口径。
type TemplateControl struct {
	Name        string  `json:"name"`
	ChannelType int     `json:"channelType"`
	BaseURL     string  `json:"baseUrl"`
	Models      string  `json:"models"`
	GroupName   string  `json:"groupName"`
	PoolId      int64   `json:"poolId"`
	Priority    int     `json:"priority"`
	Weight      int     `json:"weight"`
	SettleRate  float64 `json:"settleRate"`
}

type TemplateGetReq struct {
	Id int `uri:"id"`
}

type TemplateUpdateReq struct {
	TemplateControl
	Id int `uri:"id"`
}

// TemplateStatusReq 快捷启停（状态开关，参考号池管理）。
type TemplateStatusReq struct {
	Id      int  `uri:"id"`
	Enabled bool `json:"enabled"`
}

type TemplateDeleteReq struct {
	Id int `uri:"id"`
}
