package dto

// RequestLogsGetPageReq 请求日志明细分页：页面平铺读可见批次的消费日志
// （supply_id 可选，给了就只看该批次）。续页靠游标而不是页码——大范围
// 的 COUNT 与 OFFSET 正是日志表不该跑的查询。明细只有消费日志（同步唯一
// 落库的类型），所以没有类型筛选；没有归属人筛选——后台全可见集，工作台
// 由服务端写死为「自己 + 子供应商」。
type RequestLogsGetPageReq struct {
	SupplyID int64  `form:"supply_id"` // 上传批次；0/缺省 = 可见集内全部批次
	Start    int64  `form:"start"`     // 起始时间（unix 秒），必填
	End      int64  `form:"end"`       // 截止时间（unix 秒，不含），必填；单次最多 15 天
	Label    string `form:"label"`     // 批次标识模糊匹配
	Model    string `form:"model"`     // 模型名，精确匹配
	// 续页游标 = 上一页最后一行的 (created_at, log_id, pool_id)，原样带回。
	CursorAt     int64 `form:"cursor_at"`
	CursorLogID  int64 `form:"cursor_log_id"`
	CursorPoolID int64 `form:"cursor_pool_id"`
	Limit        int   `form:"limit"` // 每页行数，默认 20，最多 200
}
