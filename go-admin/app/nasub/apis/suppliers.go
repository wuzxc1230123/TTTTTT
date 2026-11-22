package apis

import (
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

type Suppliers struct {
	api.Api
}

// supplierCaller is the channels.Caller for the users API: the same reach
// judgement every scope in the module uses.
func supplierCaller(c *gin.Context) channels.Caller { return nasubCaller(c) }

// ListSuppliers
//
//	@Summary      供应商列表（分页）
//	@Description  data_scope=1 见全部；否则仅自己创建的账号。账号/昵称模糊匹配
//	@Tags         nasub-users
//	@Param        username   query  string  false  "账号模糊匹配"
//	@Param        nick_name  query  string  false  "昵称模糊匹配"
//	@Param        pageIndex  query  int     false  "页码，从 1 起"
//	@Param        pageSize   query  int     false  "每页条数"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/users [get]
func (e Suppliers) ListSuppliers(c *gin.Context) {
	s := service.Suppliers{}
	req := dto.SuppliersGetPageReq{}
	list := make([]dto.SupplierView, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.List(c.Request.Context(), supplierCaller(c), req, &list, &count); err != nil {
		e.Error(500, err, "获取供应商列表失败")
		return
	}
	e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
}

// CreateSupplier
//
//	@Summary      直接创建供应商账号
//	@Description  建 sys_user（工作台角色）+ 供应商档案，一步完成；免 proof（不触碰既有账号）
//	@Tags         nasub-users
//	@Accept       json
//	@Param        body  body  dto.SupplierCreateReq  true  "用户名/密码/昵称"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router       /api/v1/nasub/users [post]
func (e Suppliers) CreateSupplier(c *gin.Context) {
	s := service.Suppliers{}
	req := dto.SupplierCreateReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	id, err := s.CreateSupplier(c.Request.Context(), req, user.GetUserId(c), user.GetUserName(c))
	if err != nil {
		e.Error(400, err, "创建供应商失败：参数不合法或名称已存在")
		return
	}
	e.OK(gin.H{"id": id}, "供应商已创建")
}

// MakeSupplier
//
//	@Summary      设为供应商
//	@Description  结构校验：账号角色的菜单须全部落在工作台子树内
//	@Tags         nasub-users
//	@Param        id  path  int  true  "sys_user id"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/users/{id}/supplier [post]
func (e Suppliers) MakeSupplier(c *gin.Context) {
	s := service.Suppliers{}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.MakeSupplier(c.Request.Context(), id, user.GetUserId(c), user.GetUserName(c)); err != nil {
		if errors.Is(err, service.ErrWorkspaceTree) {
			e.Error(409, err, err.Error())
			return
		}
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "已设为供应商")
}

// UnmakeSupplier
//
//	@Summary      取消供应商
//	@Description  前置校验：名下无渠道（含软删）且无结账记录
//	@Tags         nasub-users
//	@Param        id  path  int  true  "sys_user id"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/users/{id}/supplier [delete]
func (e Suppliers) UnmakeSupplier(c *gin.Context) {
	s := service.Suppliers{}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.UnmakeSupplier(c.Request.Context(), id, user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "已取消供应商身份")
}

// RecordSettlement
//
//	@Summary      登记一笔结账
//	@Description  只追加；金额 0-10^12，备注 ≤200 字
//	@Tags         nasub-users
//	@Accept       json
//	@Param        id    path  int                   true  "sys_user id"
//	@Param        body  body  dto.SettlementReq     true  "金额与备注"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/users/{id}/settlements [post]
func (e Suppliers) RecordSettlement(c *gin.Context) {
	s := service.Suppliers{}
	req := dto.SettlementReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := s.RecordSettlement(c.Request.Context(), supplierCaller(c), req, user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "已登记结账")
}

// GetReconciliation
//
//	@Summary      供应商对账（已用/已结/待结/上次结账）
//	@Description  登记结账弹窗的数据源：已用含软删渠道（对账口径），已结为全部流水合计（增量口径）；与工作台的数字同源
//	@Tags         nasub-users
//	@Param        id  path  int  true  "sys_user id"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router       /api/v1/nasub/users/{id}/reconciliation [get]
func (e Suppliers) GetReconciliation(c *gin.Context) {
	s := service.Suppliers{}
	req := dto.MakeSupplierReq{}
	out := dto.OwnSettlements{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := s.Reconciliation(c.Request.Context(), supplierCaller(c), req.Id, &out); err != nil {
		e.Error(500, err, "操作失败，请稍后再试")
		return
	}
	e.OK(out, "ok")
}

// ExportStatement
//
//	@Summary      导出对账单（CSV）
//	@Description  一个供应商一个期间：汇总（期间消耗/期间结账/全周期待结）+ 期间结账明细（含冲销）+ 期间渠道消耗
//	@Tags         nasub-users
//	@Param        id     path  int   true  "sys_user id"
//	@Param        start  query int   true  "起始 Unix 秒（含）"
//	@Param        end    query int   true  "截止 Unix 秒（不含）"
//	@Security    Bearer
//	@Success      200  {file} csv
//	@Router       /api/v1/nasub/users/{id}/statement [get]
func (e Suppliers) ExportStatement(c *gin.Context) {
	s := service.Suppliers{}
	req := dto.MakeSupplierReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	start, err1 := strconv.ParseInt(c.Query("start"), 10, 64)
	end, err2 := strconv.ParseInt(c.Query("end"), 10, 64)
	if err1 != nil || err2 != nil || start <= 0 || end <= start {
		e.Error(400, nil, "需要有效的 start/end 时间范围")
		return
	}
	var out dto.Statement
	if err := s.Statement(c.Request.Context(), supplierCaller(c), req.Id, start, end, &out); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	w := c.Writer
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="statement-%s-%d.csv"`, out.Username, time.Now().Unix()))
	w.WriteHeader(http.StatusOK)
	cw := csv.NewWriter(w)
	day := func(ts int64) string { return time.Unix(ts, 0).Format("2006-01-02 15:04") }
	f6 := func(v float64) string { return strconv.FormatFloat(v, 'f', 6, 64) }
	row := func(cells ...string) { _ = cw.Write(cells) }
	row("供应商", out.Username+" ("+out.NickName+")")
	row("期间", day(start)+" ~ "+day(end))
	row("生成时间", day(time.Now().Unix()))
	row("口径", "已用=日志聚合（含已删除渠道）；金额=美元；已结=流水合计（含冲销）")
	row("")
	row("汇总")
	row("期间消耗（面额）", f6(out.PeriodUsedUsd))
	row("期间应付（面额×各渠道折扣）", f6(out.PeriodPayableUsd))
	row("期间结账（净额，含冲销）", f6(out.PeriodSettledUsd))
	row("全周期已用", f6(out.UsedUsd))
	row("全周期已结", f6(out.SettledUsd))
	row("全周期待结（负数=预付结余）", f6(out.PendingUsd))
	if out.LastSettledAt != nil {
		row("上次结账", day(*out.LastSettledAt))
	}
	if out.AsOf != nil {
		row("快照时间", day(*out.AsOf))
	}
	if len(out.Degraded) > 0 {
		row("注意", "以下号池未能读取，期间消耗为部分值: "+strings.Join(out.Degraded, ", "))
	}
	row("")
	row("期间结账明细")
	row("时间", "金额", "备注", "冲销")
	for _, p := range out.Payments {
		rev := ""
		if p.ReversesId > 0 {
			rev = fmt.Sprintf("冲销 #%d", p.ReversesId)
		}
		row(p.Time, f6(p.AmountUsd), p.Note, rev)
	}
	row("")
	row("期间渠道消耗")
	row("渠道ID", "名称", "模板", "号池", "面额（美元）", "折扣", "应付（美元）")
	for _, ch := range out.Channels {
		row(strconv.Itoa(ch.ChannelId), ch.Name, ch.Template, ch.Pool, f6(ch.UsedUsd), f6(ch.Rate), f6(ch.PayableUsd))
	}
	cw.Flush()
	_ = audit.Write(c.Request.Context(), runtime.Orm(), audit.Record{ActorID: int(supplierCaller(c).UserID),
		ActorName: supplierCaller(c).Username, Action: "settlement.statement", Target: "user",
		TargetID: strconv.Itoa(req.Id), Success: true,
		Detail: audit.Detail{"start": start, "end": end, "period_used_usd": out.PeriodUsedUsd}})
}

// GetSettleItems
//
//	@Summary      按渠道结算行（登记结账弹窗勾选用）
//	@Param        id     path  int  true  "sys_user id"
//	@Param        start  query int  false "起始 Unix 秒；0 = 自上次结账（无则全周期）"
//	@Param        end    query int  false "截止 Unix 秒；0 = 现在"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router       /api/v1/nasub/users/{id}/settle-items [get]
func (e Suppliers) GetSettleItems(c *gin.Context) {
	s := service.Suppliers{}
	uri := dto.MakeSupplierReq{}
	q := dto.SettleItemsReq{}
	var out dto.SettleItemsResp
	if err := e.MakeContext(c).MakeOrm().Bind(&q, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&uri); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := s.SettleItems(c.Request.Context(), supplierCaller(c), uri.Id, q, &out); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// ListSettlements
//
//	@Summary      供应商的结账记录（分页）
//	@Param        id         path  int     false  "sys_user id"
//	@Param        start      query int     false  "起始 Unix 秒（含）"
//	@Param        end        query int     false  "截止 Unix 秒（不含）"
//	@Param        pageIndex  query int     false  "页码，从 1 起"
//	@Param        pageSize   query int     false  "每页条数"
//	@Tags         nasub-users
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/users/{id}/settlements [get]
func (e Suppliers) ListSettlements(c *gin.Context) {
	s := service.Suppliers{}
	req := dto.SettlementsGetPageReq{}
	list := make([]dto.SettlementRow, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	sumUsd, err := s.ListSettlements(c.Request.Context(), supplierCaller(c), req.Id, req, &list, &count)
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	// sumUsd 为窗口净额合计（全部筛选行，含冲销）：弹窗合计条
	e.OK(gin.H{"list": list, "count": count, "pageIndex": req.GetPageIndex(),
		"pageSize": req.GetPageSize(), "sumUsd": sumUsd}, "ok")
}
