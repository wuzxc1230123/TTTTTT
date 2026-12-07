package dto

// ChannelGroupView 一行 = 一个渠道分组。ChannelType 是本分组的渠道类型
//（new-api 渠道号；一个类型可挂多个分组），Models 是逗号分隔的可用模型
// 范围原始串（保存时必选；存量行可能为空 = 该组不收窄），页面自行拆分。
type ChannelGroupView struct {
	Id          int     `json:"id"`
	Name        string  `json:"name"`
	ChannelType int     `json:"channelType"`
	SettleRate  float64 `json:"settleRate"`
	Models      string  `json:"models"`
	Enabled     bool    `json:"enabled"`
}

// ChannelGroupSaveReq 新建/保存一个分组：分组名唯一（≤40 字符）、
// 0 < settleRate <= 1000（1 = 面额）、类型在白名单内（同类型可建多个分组）；
// models 必选（「不限制」已下线），逐名校验后落库：组内模板的可选模型由
// 这个范围收窄。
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
