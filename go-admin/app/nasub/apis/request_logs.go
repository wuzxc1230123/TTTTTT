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
// 站点请求日志的读侧。页面直接平铺读明细（GET /request-logs：可见批次的
// 逐条消费日志，可按批次 / 人 / 标识 / 模型 / 渠道收窄），数字由页面自己
// 聚合，服务端不再落汇总。数据由 worker 从站点的日志导出流抄进应用库：
// 只落有归属的消费日志，只保留 15 天。
type RequestLogs struct {
	api.Api
}

// List
//
//	@Summary      请求日志明细（平铺，续页游标）
//	@Description  调用者可见集内全部批次在时间范围内的逐条消费日志（可按批次收窄）：时间、类型、模型、Tokens、额度、耗时；时间倒序，next 为下一页游标（null = 没有了），不提供总数
//	@Tags         nasub-requestlogs
//	@Param        supply_id       query  int     false  "上传批次 id；0/缺省 = 可见集内全部批次"
//	@Param        start           query  int     true   "起始时间（unix 秒）"
//	@Param        end             query  int     true   "截止时间（unix 秒，不含）；单次最多 15 天"
//	@Param        label           query  string  false  "批次标识模糊匹配"
//	@Param        model           query  string  false  "模型名，精确匹配"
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
	f := nasubCaller(c).Scope()
	page, err := requestlog.Logs(c.Request.Context(), runtime.Orm(), requestlog.LogsQuery{
		SupplyID: req.SupplyID, Start: req.Start, End: req.End,
		Scope: requestlog.Scope{UserIDs: f.UserIDs, UserID: f.UserID, AdminID: f.AdminID},
		Label: req.Label, Model: req.Model,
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

// RequestLogOwn 请求日志查询（供应商工作台）：调用者读自己名下的请求
// 日志，外加自己名下子供应商的——归属由服务端写死为「调用者的整个家族」
// （channels.OwnerIDsOf：总代读自己 + 家族，普通供应商就是自己一个人），
// portal 读侧不接受任何归属参数，也不走后台的可见集解析（那是后台的
// 口径）。路由组不挂 SupplierGuard：供应商就是这里的调用者。
type RequestLogOwn struct {
	api.Api
}

// OwnList
//
//	@Summary      我的请求日志明细（供应商工作台，平铺，续页游标）
//	@Description  自己与名下子供应商的批次在时间范围内的逐条消费日志（可按批次收窄）；与后台明细同一张表，归属由服务端写死为调用者的整个家族
//	@Tags         nasub-requestlogs
//	@Param        supply_id       query  int     false  "上传批次 id；0/缺省 = 家族内全部批次"
//	@Param        start           query  int     true   "起始时间（unix 秒）"
//	@Param        end             query  int     true   "截止时间（unix 秒，不含）；单次最多 15 天"
//	@Param        label           query  string  false  "批次标识模糊匹配"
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
	// 可见集 = 调用者的整个家族（自己 + 子供应商）；OwnerIDsOf 恒含调用者
	// 本人，所以最差也是只读自己，不会放空成「不加过滤」。
	owners := channels.OwnerIDsOf(c.Request.Context(), runtime.Orm(), nasubCaller(c).UserID)
	page, err := requestlog.Logs(c.Request.Context(), runtime.Orm(), requestlog.LogsQuery{
		SupplyID: req.SupplyID, Start: req.Start, End: req.End,
		Scope: requestlog.Scope{UserIDs: owners},
		Label: req.Label, Model: req.Model,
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
