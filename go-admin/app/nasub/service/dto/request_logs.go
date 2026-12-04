package dto

import (
	"go-admin/common/dto"
)

// RequestLogSuppliesGetPageReq 请求日志主表搜索：一行 = 一个上传批次在时间
// 范围内的请求汇总（「供货管理 · 请求日志」页的主表）。时间范围必填——它
// 是明细表分区裁剪的前提。
type RequestLogSuppliesGetPageReq struct {
	dto.Pagination `search:"-"`

	Start int64 `form:"start"` // 起始时间（unix 秒），必填
	End   int64 `form:"end"`   // 截止时间（unix 秒，不含），必填；单次最多 15 天
	// UserID 按归属供应商收窄（总代的 id 读整个家族）；缺省 = 调用者可见集。
	UserID int64  `form:"user_id"`
	Label  string `form:"label"`  // 批次标识模糊匹配
	Type   int    `form:"type"`   // 渠道分类（提交时的类型号）
	Status int    `form:"status"` // 批次状态：1 启用 / 2 停用；0/缺省 = 不限
	// Model 只汇总这一个模型：主表改读明细（汇总表没有模型粒度），范围上限不变。
	Model string `form:"model"`
}

// RequestLogsGetPageReq 请求日志明细分页：续页靠游标而不是页码——大范围
// 的 COUNT 与 OFFSET 正是日志表不该跑的查询。明细只有消费日志（同步唯一
// 落库的类型），所以没有类型筛选。
type RequestLogsGetPageReq struct {
	SupplyID int64  `form:"supply_id"` // 上传批次，必填
	Start    int64  `form:"start"`     // 起始时间（unix 秒），必填
	End      int64  `form:"end"`       // 截止时间（unix 秒，不含），必填；单次最多 15 天
	Model    string `form:"model"`     // 模型名，精确匹配
	// ChannelID 该批次下的一个渠道（批次下有多个渠道时的收窄）。
	ChannelID int64 `form:"channel_id"`
	// 续页游标 = 上一页最后一行的 (created_at, log_id, pool_id)，原样带回。
	CursorAt     int64 `form:"cursor_at"`
	CursorLogID  int64 `form:"cursor_log_id"`
	CursorPoolID int64 `form:"cursor_pool_id"`
	Limit        int   `form:"limit"` // 每页行数，默认 20，最多 200
}
