package dto

// BroadcastGetPageReq 播报列表搜索（服务端分页）：keyword 对标题/正文模糊
// 匹配；status 过滤启用状态。bool 的零值分不出「不过滤」，故用字符串：
// "enabled" / "disabled"，空 = 全部（同 proxy-pool status 的做法）。
type BroadcastGetPageReq struct {
	Pagination `search:"-"`
	Keyword    string `form:"keyword"`
	Status     string `form:"status"` // enabled / disabled；空 = 全部
}

// BroadcastControl 新增/修改播报的表单：标题必填（≤64 字），正文可选
// （≤255 字）。
type BroadcastControl struct {
	Title   string `json:"title"`
	Content string `json:"content"`
}

// BroadcastIdReq 定位一条播报（修改/启停/删除）。
type BroadcastIdReq struct {
	Id int `uri:"id"`
}

// BroadcastStatusReq 启停一条播报：enabled=false 立即从导航栏撤下。
type BroadcastStatusReq struct {
	Id      int  `uri:"id"`
	Enabled bool `json:"enabled"`
}

// BroadcastView 一行播报。createdAt 是 unix 秒（前端统一 fmtMinute 渲染）。
type BroadcastView struct {
	Id        int    `json:"id"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	Enabled   bool   `json:"enabled"`
	CreatedAt int64  `json:"createdAt"` // unix 秒
}
