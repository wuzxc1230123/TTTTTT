package dto

// TypeModelsView 一行 = 一个供应商类型（渠道类型）的可选模型清单。
// Models 是逗号分隔的原始串（与 Template.Models 同口径），页面自行拆分。
type TypeModelsView struct {
	ChannelType int    `json:"channelType"`
	Models      string `json:"models"`
}

// TypeModelsSaveReq 保存一个类型的清单：models 为空表示解除限制（删行，
// 该类型的模板恢复自由填写模型）。
type TypeModelsSaveReq struct {
	ChannelType int    `uri:"channel_type"`
	Models      string `json:"models"`
}
