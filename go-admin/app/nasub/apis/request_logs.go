package apis

import (
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/requestlog"
)

// RequestLogs 请求日志查询（后台专用，路由上另有 SupplierGuard 硬边界）：
// 站点请求日志的读侧。主表是上传批次（nasub_supply）在时间范围内的请求
// 汇总，子表是一个批次的逐条明细——与「上号」页的主表 / 子表同一层关系。
// 数据由 worker 从站点的日志导出流抄进应用库：只落有归属的消费日志，
// 只保留 15 天。
type RequestLogs struct {
	api.Api
}

// Supplies
//
//	@Summary      请求日志主表（批次 × 时间范围，分页）
//	@Description  一行 = 一个上传批次在时间范围内的请求汇总（请求数/Tokens/额度/耗时），只列有请求的批次，消耗多的在前；按人、时间、批次信息筛选
//	@Tags         nasub-requestlogs
//	@Param        start      query  int     true   "起始时间（unix 秒）"
//	@Param        end        query  int     true   "截止时间（unix 秒，不含）；单次最多 15 天"
//	@Param        user_id    query  int     false  "按归属供应商过滤（总代含名下家族）"
//	@Param        label      query  string  false  "批次标识模糊匹配"
//	@Param        type       query  int     false  "渠道分类"
//	@Param        status     query  int     false  "批次状态：1 启用 / 2 停用"
//	@Param        model      query  string  false  "只汇总这一个模型"
//	@Param        pageIndex  query  int     false  "页码，从 1 起"
//	@Param        pageSize   query  int     false  "每页条数"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/request-logs/supplies [get]
func (e RequestLogs) Supplies(c *gin.Context) {
	req := dto.RequestLogSuppliesGetPageReq{}
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).Errors; err != nil {
		e.Errors = err
		return
	}
	if req.UserID < 0 {
		e.Error(400, nil, "无效的 user_id")
		return
	}
	scope, owners := requestLogScope(c, req.UserID)
	page, err := requestlog.Supplies(c.Request.Context(), runtime.Orm(), requestlog.SuppliesQuery{
		Start: req.Start, End: req.End, Scope: scope, OwnerIDs: owners,
		Label: req.Label, Type: req.Type, Status: req.Status, Model: req.Model,
		PageIndex: req.GetPageIndex(), PageSize: req.GetPageSize(),
		QuotaPerUnit: quotaPerUnit(),
	})
	if err != nil {
		clientErr(&e.Api, err, "获取请求日志失败")
		return
	}
	e.OK(page, "ok")
}

// List
//
//	@Summary      请求日志明细（续页游标）
//	@Description  一个批次在时间范围内的逐条消费日志：时间、类型、模型、Tokens、额度、耗时；时间倒序，next 为下一页游标（null = 没有了），不提供总数
//	@Tags         nasub-requestlogs
//	@Param        supply_id       query  int     true   "上传批次 id"
//	@Param        start           query  int     true   "起始时间（unix 秒）"
//	@Param        end             query  int     true   "截止时间（unix 秒，不含）；单次最多 15 天"
//	@Param        model           query  string  false  "模型名，精确匹配"
//	@Param        channel_id      query  int     false  "该批次下的一个渠道"
//	@Param        cursor_at       query  int     false  "续页游标：上一页最后一行的 created_at"
//	@Param        cursor_log_id   query  int     false  "续页游标：上一页最后一行的 log_id"
//	@Param        cursor_pool_id  query  int     false  "续页游标：上一页最后一行的 pool_id"
//	@Param        limit           query  int     false  "每页行数，默认 20，最多 200"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/request-logs [get]
func (e RequestLogs) List(c *gin.Context) {
	req := dto.RequestLogsGetPageReq{}
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).Errors; err != nil {
		e.Errors = err
		return
	}
	scope, _ := requestLogScope(c, 0)
	page, err := requestlog.Logs(c.Request.Context(), runtime.Orm(), requestlog.LogsQuery{
		SupplyID: req.SupplyID, Start: req.Start, End: req.End, Scope: scope,
		Model: req.Model, ChannelID: req.ChannelID,
		Cursor:       requestlog.Cursor{CreatedAt: req.CursorAt, LogID: req.CursorLogID, PoolID: req.CursorPoolID},
		Limit:        req.Limit,
		QuotaPerUnit: quotaPerUnit(),
	})
	if err != nil {
		clientErr(&e.Api, err, "获取请求日志失败")
		return
	}
	e.OK(page, "ok")
}

// requestLogScope settles who the caller may read (the same scope every
// other nasub read uses) and, when they picked a person, which owners that
// names. A person filter narrows the scope; it never widens it — the service
// intersects the two.
func requestLogScope(c *gin.Context, userID int64) (requestlog.Scope, []int64) {
	f := nasubCaller(c).Scope()
	scope := requestlog.Scope{UserIDs: f.UserIDs, UserID: f.UserID, AdminID: f.AdminID}
	if userID <= 0 {
		return scope, nil
	}
	return scope, channels.OwnerIDsOf(c.Request.Context(), runtime.Orm(), userID)
}

// RequestLogOwn 请求日志查询（供应商工作台）：调用者只能读自己名下的
// 请求日志。归属由服务端写死为调用者的用户 id——portal 读侧不接受
// user_id 参数（DTO 里的字段进来即被忽略），也不走 requestLogScope 的
// 可见集解析（那是后台的口径）；总代在工作台同样只见自己名下的，不含
// 家族。路由组不挂 SupplierGuard：供应商就是这里的调用者。
type RequestLogOwn struct {
	api.Api
}

// OwnSupplies
//
//	@Summary      我的请求日志主表（供应商工作台，分页）
//	@Description  与后台主表同一张表、同一套筛选（时间 / 批次标识 / 类型 / 状态 / 模型），但归属写死为调用者本人：只列自己名下批次在时间范围内的请求汇总
//	@Tags         nasub-requestlogs
//	@Param        start      query  int     true   "起始时间（unix 秒）"
//	@Param        end        query  int     true   "截止时间（unix 秒，不含）；单次最多 15 天"
//	@Param        label      query  string  false  "批次标识模糊匹配"
//	@Param        type       query  int     false  "渠道分类"
//	@Param        status     query  int     false  "批次状态：1 启用 / 2 停用"
//	@Param        model      query  string  false  "只汇总这一个模型"
//	@Param        pageIndex  query  int     false  "页码，从 1 起"
//	@Param        pageSize   query  int     false  "每页条数"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/portal/request-logs/supplies [get]
func (e RequestLogOwn) OwnSupplies(c *gin.Context) {
	req := dto.RequestLogSuppliesGetPageReq{}
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).Errors; err != nil {
		e.Errors = err
		return
	}
	// req.UserID 一律不采：工作台的归属是调用者本人，请求带什么都不看。
	page, err := requestlog.Supplies(c.Request.Context(), runtime.Orm(), requestlog.SuppliesQuery{
		Start: req.Start, End: req.End, Scope: requestlog.Scope{UserID: nasubCaller(c).UserID},
		Label: req.Label, Type: req.Type, Status: req.Status, Model: req.Model,
		PageIndex: req.GetPageIndex(), PageSize: req.GetPageSize(),
		QuotaPerUnit: quotaPerUnit(),
	})
	if err != nil {
		clientErr(&e.Api, err, "获取请求日志失败")
		return
	}
	e.OK(page, "ok")
}

// OwnList
//
//	@Summary      我的请求日志明细（供应商工作台，续页游标）
//	@Description  自己名下一个批次在时间范围内的逐条消费日志；与后台明细同一张表，归属写死为调用者本人
//	@Tags         nasub-requestlogs
//	@Param        supply_id       query  int     true   "上传批次 id"
//	@Param        start           query  int     true   "起始时间（unix 秒）"
//	@Param        end             query  int     true   "截止时间（unix 秒，不含）；单次最多 15 天"
//	@Param        model           query  string  false  "模型名，精确匹配"
//	@Param        cursor_at       query  int     false  "续页游标：上一页最后一行的 created_at"
//	@Param        cursor_log_id   query  int     false  "续页游标：上一页最后一行的 log_id"
//	@Param        cursor_pool_id  query  int     false  "续页游标：上一页最后一行的 pool_id"
//	@Param        limit           query  int     false  "每页行数，默认 20，最多 200"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/portal/request-logs [get]
func (e RequestLogOwn) OwnList(c *gin.Context) {
	req := dto.RequestLogsGetPageReq{}
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).Errors; err != nil {
		e.Errors = err
		return
	}
	page, err := requestlog.Logs(c.Request.Context(), runtime.Orm(), requestlog.LogsQuery{
		SupplyID: req.SupplyID, Start: req.Start, End: req.End,
		Scope: requestlog.Scope{UserID: nasubCaller(c).UserID},
		Model: req.Model, ChannelID: req.ChannelID,
		Cursor:       requestlog.Cursor{CreatedAt: req.CursorAt, LogID: req.CursorLogID, PoolID: req.CursorPoolID},
		Limit:        req.Limit,
		QuotaPerUnit: quotaPerUnit(),
	})
	if err != nil {
		clientErr(&e.Api, err, "获取请求日志失败")
		return
	}
	e.OK(page, "ok")
}

// quotaPerUnit is the quota-per-dollar the page's figures divide by: the
// home pool's unit, the same one the channel and batch lists price with.
func quotaPerUnit() float64 {
	pools := runtime.Pools()
	if pools == nil {
		return 0
	}
	if home := pools.Home(); home != nil {
		return home.QuotaPerUnit
	}
	return 0
}
