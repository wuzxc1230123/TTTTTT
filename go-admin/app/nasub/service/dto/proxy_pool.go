package dto

import (
	"go-admin/common/dto"
)

// ProxyPoolGetPageReq 代理池列表搜索（服务端分页）：label 模糊匹配备注或
// host；status 过滤心跳状态。状态里 0（未检测）是合法值，int 的零值分不
// 出「不过滤」，故用字符串："alive"=可用 / "dead"=不可用 / "unknown"=未
// 检测，空 = 全部（同 templates 页 All 的做法）。
type ProxyPoolGetPageReq struct {
	dto.Pagination `search:"-"`
	Label          string `form:"label"`  // 备注/地址模糊匹配
	Status         string `form:"status"` // alive / dead / unknown；空 = 全部
}

// ProxyPoolAddItem 一条待入库代理：前端把「备注输入框 + 多行地址」解析成
// 结构（备注对整批复用），后端再校验一次（URL 须为 http/https/socks5/
// socks5h）。
type ProxyPoolAddItem struct {
	Label string `json:"label"` // 备注（可选）
	Url   string `json:"url"`   // socks5://user:pass@host:port 或 http(s)://…
}

// ProxyPoolAddReq 批量入库请求：至少一条；重复（批内或库内按 host:port）
// 不整单拒绝，逐条跳过并在结果里给原因。
type ProxyPoolAddReq struct {
	Items []ProxyPoolAddItem `json:"items"`
}

// ProxyPoolSkip 一条被跳过的代理及原因（格式非法 / 重复）。
type ProxyPoolSkip struct {
	Url    string `json:"url"`
	Reason string `json:"reason"`
}

// ProxyPoolAddResult 批量入库结果：added 条落库，skipped 逐条带原因。
type ProxyPoolAddResult struct {
	Added   int             `json:"added"`
	Skipped []ProxyPoolSkip `json:"skipped"`
}

// ProxyPoolIdReq 定位一条代理（删除）。
type ProxyPoolIdReq struct {
	Id int `uri:"id"`
}

// ProxyPoolRemoveResult 删除结果：migrated = 引用该代理的池内渠道被迁到
// 可用替补的条数（与心跳判死同一迁移机制，删除即更换、不等下一轮心跳）；
// 池内没有可用替补时 cleared = 引用渠道被重置为直连（代理清空）的条数
// ——代理行已删，引用留着只会一直拨错。
type ProxyPoolRemoveResult struct {
	Migrated int `json:"migrated"`
	Cleared  int `json:"cleared"`
}

// ProxyPoolView 一行 = 一条代理。凭据不回显，只有 hasAuth 标记；状态字段
// 由后台心跳维护，页面只读。
type ProxyPoolView struct {
	Id          int    `json:"id"`
	Label       string `json:"label"`
	Scheme      string `json:"scheme"`  // http / https / socks5 / socks5h
	Host        string `json:"host"`    // host:port
	HasAuth     bool   `json:"hasAuth"` // 是否带账号密码
	Status      int    `json:"status"`  // 0 未检测 / 1 可用 / 2 不可用
	LatencyMs   int    `json:"latencyMs"`
	FailCount   int    `json:"failCount"`
	LastCheckAt int64  `json:"lastCheckAt"` // unix 秒；0 = 从未检测
	LastError   string `json:"lastError"`
	CreateBy    int    `json:"createBy"`
	CreatedAt   int64  `json:"createdAt"` // unix 秒
}
