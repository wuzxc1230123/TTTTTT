package dto

// ModelConfigGetPageReq 模型配置列表搜索（服务端分页）：channel_type 精确
// 过滤；keyword 对模型名模糊匹配；status 过滤启用状态。bool 的零值分不出
// 「不过滤」，故用字符串："enabled" / "disabled"，空 = 全部（同播报的
// 做法）。前端默认带 status=enabled 进页面，后端不替请求做这个默认。
type ModelConfigGetPageReq struct {
	Pagination  `search:"-"`
	ChannelType string `form:"channelType"` // 空 = 不过滤类型
	Keyword     string `form:"keyword"`     // 模型名模糊匹配
	Status      string `form:"status"`      // enabled / disabled；空 = 全部
}

// ModelConfigBatchAddReq 批量添加模型：一个渠道类型 + 一组模型名（多行
// 文本框拆来）。已存在的名字跳过不报错，回执里带计数。
type ModelConfigBatchAddReq struct {
	ChannelType string   `json:"channelType"`
	Names       []string `json:"names"`
}

// ModelConfigStatusReq 批量启停：ids 非空；行内启停 = ids 只有一个。
type ModelConfigStatusReq struct {
	Ids     []int `json:"ids"`
	Enabled bool  `json:"enabled"`
}

// ModelConfigBatchAddView 批量添加的回执：added 是新建行数，skipped 是因
// 已存在而跳过的名字数（去重、超限的在服务端直接拒绝，不进 skipped）。
type ModelConfigBatchAddView struct {
	Added   int `json:"added"`
	Skipped int `json:"skipped"`
}

// ModelConfigView 一行模型配置。
type ModelConfigView struct {
	Id          int    `json:"id"`
	ChannelType string `json:"channelType"`
	Model       string `json:"model"`
	Enabled     bool   `json:"enabled"`
}
