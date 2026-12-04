package dto

// TypeModelsView 一行 = 一个供应商类型（渠道类型）的可选模型清单。
// Models 是逗号分隔的原始串（与 Template.Models 同口径），页面自行拆分；
// Disabled 是其中停用中的部分（页面据此渲染启停开关）。
type TypeModelsView struct {
	ChannelType int    `json:"channelType"`
	Models      string `json:"models"`
	Disabled    string `json:"disabled"`
}

// TypeModelsSaveReq 保存一个类型的清单：models 为全量名单（空清单被拒，
// 「解除限制」已下线），disabled 为其中停用中的部分（不在 models 里的名字
// 被忽略）；清单不提供删除——不要的模型停用即可。
type TypeModelsSaveReq struct {
	ChannelType int    `uri:"channel_type"`
	Models      string `json:"models"`
	Disabled    string `json:"disabled"`
}
