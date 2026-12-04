package dto

// ChannelGroupView 一行 = 一个渠道分组。ChannelType 是本分组的渠道类型
//（new-api 渠道号），Models 是逗号分隔的可用模型范围原始串（空 = 不限
// 制，与 Template.Models 同口径），页面自行拆分。
type ChannelGroupView struct {
	Id          int     `json:"id"`
	Name        string  `json:"name"`
	ChannelType int     `json:"channelType"`
	SettleRate  float64 `json:"settleRate"`
	Models      string  `json:"models"`
	Enabled     bool    `json:"enabled"`
}

// ChannelGroupSaveReq 新建/保存一个分组：0 < settleRate <= 1000（1 = 面额）；
// channelType 不得与其他分组占用冲突；models 空 = 不限制（该范围在该类型
// 下替代类型白名单约束模板可选模型）。
type ChannelGroupSaveReq struct {
	Name        string  `json:"name"`
	ChannelType int     `json:"channelType"`
	SettleRate  float64 `json:"settleRate"`
	Models      string  `json:"models"`
}

// ChannelGroupIdReq 定位一个分组（更新/删除）。
type ChannelGroupIdReq struct {
	Id int `uri:"id"`
}

// ChannelGroupStatusReq 快捷启停（状态开关，参考模板管理）：停用视同未
// 分组（折扣面价 1、模型可选按类型白名单），配置保留。
type ChannelGroupStatusReq struct {
	Id      int  `uri:"id"`
	Enabled bool `json:"enabled"`
}
