package dto

// DiscountGroupGetPageReq 折扣分组列表搜索（服务端分页）：name 对分组名称
// 模糊匹配；status 过滤启用状态（enabled/disabled），空 = 全部——页面默认
// 传 enabled（进页面先看在用的分组）。bool 的零值分不出「不过滤」，故用
// 字符串（同站点/模型配置的做法）。
type DiscountGroupGetPageReq struct {
	Pagination `search:"-"`
	Name       string `form:"name"`
	Status     string `form:"status"` // enabled / disabled；空 = 全部
}

// DiscountGroupControl 新增/修改折扣分组的表单：名字、优先级与权重——启停
// 走独立的 status 端点，折扣项走 details 端点整批进退。优先级与权重是备注
// 性数值（0~9999，仅登记展示，不参与排序与选用）。
type DiscountGroupControl struct {
	Name     string `json:"name"`
	Priority int    `json:"priority"`
	Weight   int    `json:"weight"`
}

// DiscountGroupIdReq 定位一个分组（修改）。
type DiscountGroupIdReq struct {
	Id int `uri:"id"`
}

// DiscountGroupStatusReq 启停一个分组：enabled=false 即整组退出选用范围。
type DiscountGroupStatusReq struct {
	Id      int  `uri:"id"`
	Enabled bool `json:"enabled"`
}

// DiscountGroupDetailsSaveReq 保存一个分组的折扣项（整批替换，后保存者为
// 准）：items 只收设了折扣的项，未出现的 (渠道类型, 模型) 即被清除。
type DiscountGroupDetailsSaveReq struct {
	Id    int                            `uri:"id"`
	Items []DiscountGroupDetailsSaveItem `json:"items"`
}

// DiscountGroupDetailsSaveItem 一条待存的折扣项：rate 0~2（0.1 = 一折，
// 1 = 面值）。
type DiscountGroupDetailsSaveItem struct {
	ChannelType string  `json:"channelType"`
	Model       string  `json:"model"`
	Rate        float64 `json:"rate"`
}

// DiscountGroupView 一行分组。updatedAt 是 unix 秒（前端 DateCell 渲染），
// updatedName 是写路径冗余的最近修改人；priority/weight 是备注性数值（仅
// 登记展示，不参与排序与选用）。
type DiscountGroupView struct {
	Id          int    `json:"id"`
	Name        string `json:"name"`
	Enabled     bool   `json:"enabled"`
	Priority    int    `json:"priority"`
	Weight      int    `json:"weight"`
	UpdatedAt   int64  `json:"updatedAt"` // unix 秒
	UpdatedName string `json:"updatedName"`
}

// DiscountGroupDetailsView 一个分组的明细：items 是「渠道类型 → 模型 → 折
// 扣」的并集清单——已设折扣的项在前（带 rate），目录启用模型补后，rate 为
// null 即该模型没有折扣（前端显示「无折扣」）。顺序按渠道类型白名单排定。
type DiscountGroupDetailsView struct {
	Id      int                        `json:"id"`
	Name    string                     `json:"name"`
	Enabled bool                       `json:"enabled"`
	Items   []DiscountGroupDetailsItem `json:"items"`
}

// DiscountGroupDetailsItem 明细里的一条：rate 为 null = 无折扣（模型在
// 目录里但没在组内设折扣）。
type DiscountGroupDetailsItem struct {
	ChannelType string   `json:"channelType"`
	Model       string   `json:"model"`
	Rate        *float64 `json:"rate"`
}
