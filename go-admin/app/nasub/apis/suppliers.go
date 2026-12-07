package apis

import (
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"strconv"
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
//	@Description  建 sys_user（工作台角色）+ 供应商档案，一步完成（不触碰既有账号，审计留痕）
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
		nasubBizErr(&e.Api, err) // ValidationError 带具体文案（用户名/密码/类型…）
		return
	}
	e.OK(gin.H{"id": id}, "供应商已创建")
}

// UpdateSupplier
//
//	@Summary      修改供应商账号
//	@Description  昵称必填；密码空 = 不改；类型 0 = 不变、1↔2 可互转（联动工作台角色），
//	@Description  3 子供应商的类型不可改（昵称/密码仍可改）
//	@Tags         nasub-users
//	@Accept       json
//	@Param        id    path  int                    true  "sys_user id"
//	@Param        body  body  dto.SupplierUpdateReq  true  "昵称/密码(可选)/类型(可选)"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router       /api/v1/nasub/users/{id} [put]
func (e Suppliers) UpdateSupplier(c *gin.Context) {
	s := service.Suppliers{}
	req := dto.SupplierUpdateReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		e.Error(400, err, "参数不合法")
		return
	}
	req.Id = id
	if err := s.Reachable(c.Request.Context(), supplierCaller(c), req.Id); err != nil {
		nasubBizErr(&e.Api, err) // 非全数据的管理员只能改自己创建链上的账号
		return
	}
	if err := s.UpdateSupplier(c.Request.Context(), req, user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err) // ValidationError 带具体文案（昵称/密码/类型…）
		return
	}
	e.OK(nil, "供应商已修改")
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
	if err := s.Reachable(c.Request.Context(), supplierCaller(c), id); err != nil {
		nasubBizErr(&e.Api, err) // 非全数据的管理员只能设自己创建的账号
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
//	@Description  前置校验：名下无渠道（含软删）、无上传批次且无结账记录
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
	if err := s.Reachable(c.Request.Context(), supplierCaller(c), id); err != nil {
		nasubBizErr(&e.Api, err) // 非全数据的管理员只能取消自己创建链上的账号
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
//	@Description  只追加；金额 0-10^12，备注 ≤200 字。id 为子供应商时结账流水记在其总代名下（家族同一本账）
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

// ExportStatement
//
//	@Summary      导出对账单（CSV）
//	@Description  一个供应商一个期间：汇总（期间消耗/期间结账/全周期待结）+ 期间结账明细（含冲销）+ 期间批次消耗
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
		fmt.Sprintf(`attachment; filename="%s"`, statementFilename(out.Username, time.Now().Unix())))
	w.WriteHeader(http.StatusOK)
	cw := csv.NewWriter(w)
	day := func(ts int64) string { return time.Unix(ts, 0).Format("2006-01-02 15:04") }
	f6 := func(v float64) string { return strconv.FormatFloat(v, 'f', 6, 64) }
	row := func(cells ...string) { _ = cw.Write(cells) }
	// 自由文本列（账号/昵称/备注/标识/分组名/提示）逐格过 csvCell：以 = + - @
	// 开头的值会被表格软件当公式执行。金额列不垫——负号在那里是数字。
	row("供应商", csvCell(out.Username+" ("+out.NickName+")"))
	row("期间", day(start)+" ~ "+day(end))
	row("生成时间", day(time.Now().Unix()))
	row("")
	row("汇总")
	row("期间消耗（面额，账单冻结值）", f6(out.PeriodUsedUsd))
	row("期间应付（面额×各渠道折扣）", f6(out.PeriodPayableUsd))
	row("期间结账（净额，含冲销）", f6(out.PeriodSettledUsd))
	row("全周期已用", f6(out.UsedUsd))
	row("全周期已结", f6(out.SettledUsd))
	row("全周期待结（负数=预付结账）", f6(out.PendingUsd))
	if out.LastSettledAt != nil {
		row("上次结账", day(*out.LastSettledAt))
	}
	if out.AsOf != nil {
		row("快照时间", day(*out.AsOf))
	}
	row("")
	row("期间结账明细")
	row("时间", "金额", "备注", "冲销")
	for _, p := range out.Payments {
		rev := ""
		if p.ReversesId > 0 {
			rev = fmt.Sprintf("冲销 #%d", p.ReversesId)
		}
		row(p.Time, f6(p.AmountUsd), csvCell(p.Note), rev)
	}
	row("")

	row("期间批次消耗（账单冻结值）")
	row("批次ID", "标识", "分类", "分组", "账单数", "面额（美元）", "折扣", "应付（美元）")
	for _, sp := range out.Supplies {
		row(strconv.Itoa(sp.SupplyId), csvCell(sp.Label), strconv.Itoa(sp.Type), csvCell(sp.Group), strconv.Itoa(sp.Bills),
			f6(sp.UsedUsd), f6(sp.Rate), f6(sp.PayableUsd))
	}
	for _, n := range out.Notes {
		row("注意", csvCell(n))
	}
	cw.Flush()
	_ = audit.Write(c.Request.Context(), runtime.Orm(), audit.Record{ActorID: int(supplierCaller(c).UserID),
		ActorName: supplierCaller(c).Username, Action: "settlement.statement", Target: "user",
		TargetID: strconv.Itoa(req.Id), Success: true,
		Detail: audit.Detail{"start": start, "end": end}})
}

// GetSettleItems
//
//	@Summary      未结算账单列表（登记结账弹窗勾选用）
//	@Description  家族口径的未结算批次账单：账单日/批次标识/分类/分组/面额/折扣/应付；过滤 + 分页
//	@Param        id          path  int     true  "sys_user id"
//	@Param        label       query string  false "批次标识模糊"
//	@Param        type        query int     false "渠道分类"
//	@Param        group_id    query int     false "渠道分组 id"
//	@Param        pageIndex   query int     false "页码，从 1 起"
//	@Param        pageSize    query int     false "每页条数"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router       /api/v1/nasub/users/{id}/settle-items [get]
func (e Suppliers) GetSettleItems(c *gin.Context) {
	s := service.Suppliers{}
	uri := dto.MakeSupplierReq{}
	q := dto.SettleItemsReq{}
	var out dto.SettleBillsResp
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

// GetSettleBillChannels
//
//	@Summary      账单的渠道消耗明细（登记结账弹窗点账单日展开）
//	@Description  一张批次账单出账时冻结的逐渠道读数与面额（nasub_settle_bill_channel）；已结算账单同样可查
//	@Param        id      path  int  true  "sys_user id"
//	@Param        billId  path  int  true  "账单 id"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router       /api/v1/nasub/users/{id}/settle-items/{billId}/channels [get]
func (e Suppliers) GetSettleBillChannels(c *gin.Context) {
	s := service.Suppliers{}
	uri := dto.SettleBillChannelsReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&uri); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	var out []dto.SettleBillChannelRow
	if err := s.SettleBillChannels(c.Request.Context(), supplierCaller(c), uri.Id, uri.BillId, &out); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// ListSettlements
//
//	@Summary      供应商的结账记录（分页）
//	@Description  id 为子供应商时读其总代名下的家族流水（结账行记在总代账上）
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

// ListSubSuppliers
//
//	@Summary      子供应商列表（总代工作台，分页）
//	@Description  仅总供应商可访问：名下（create_by 链）level=3 的子供应商，
//	@Description  带名下渠道（主表批次数）与总消耗（usedUsd，自己的用量读数；家族归结到总代结算）
//	@Tags         nasub-subs
//	@Param        username   query  string  false  "账号模糊匹配"
//	@Param        nick_name  query  string  false  "昵称模糊匹配"
//	@Param        pageIndex  query  int     false  "页码，从 1 起"
//	@Param        pageSize   query  int     false  "每页条数"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/portal/subs [get]
func (e Suppliers) ListSubSuppliers(c *gin.Context) {
	s := service.Suppliers{}
	req := dto.SubSuppliersGetPageReq{}
	list := make([]dto.SupplierView, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.ListSubSuppliers(c.Request.Context(), supplierCaller(c).UserID, req, &list, &count); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
}

// CreateSubSupplier
//
//	@Summary      总代创建子供应商
//	@Description  建 sys_user（工作台角色，create_by=总代）+ level=3 档案，一步完成；
//	@Description  仅总供应商可调用（服务内校验，防角色配置漂移直调）
//	@Tags         nasub-subs
//	@Accept       json
//	@Param        body  body  dto.SubCreateReq  true  "用户名/密码/昵称"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router       /api/v1/nasub/portal/subs [post]
func (e Suppliers) CreateSubSupplier(c *gin.Context) {
	s := service.Suppliers{}
	req := dto.SubCreateReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	caller := supplierCaller(c)
	id, err := s.CreateSubSupplier(c.Request.Context(), caller.UserID, req, caller.Username)
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(gin.H{"id": id}, "子供应商已创建")
}

// UpdateSubSupplier
//
//	@Summary      总代修改子供应商
//	@Description  仅总代可调用：名下（create_by 链）level=3 的子供应商，
//	@Description  改昵称（必填）与重置密码（空 = 不改）；类型不可改
//	@Tags         nasub-subs
//	@Accept       json
//	@Param        id    path  int                 true  "sys_user id"
//	@Param        body  body  dto.SubUpdateReq    true  "昵称/密码(可选)"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router       /api/v1/nasub/portal/subs/{id} [put]
func (e Suppliers) UpdateSubSupplier(c *gin.Context) {
	s := service.Suppliers{}
	req := dto.SubUpdateReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		e.Error(400, err, "参数不合法")
		return
	}
	req.Id = id
	caller := supplierCaller(c)
	if err := s.UpdateSubSupplier(c.Request.Context(), caller.UserID, req, caller.Username); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "子供应商已修改")
}

// SetSupplierStatus
//
//	@Summary      供应商账号启停
//	@Description  翻 sys_user.status（"2" 启用 / "1" 停用）。框架登录按 status='2'
//	@Description  过滤，停用即登录被拒；供应商可达的接口挂 ActiveGuard 兜住旧 JWT。
//	@Tags         nasub-users
//	@Param        id    path  int                    true  "sys_user id"
//	@Param        body  body  dto.SupplierStatusReq  true  "enabled"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router       /api/v1/nasub/users/{id}/status [post]
func (e Suppliers) SetSupplierStatus(c *gin.Context) {
	s := service.Suppliers{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	req := dto.SupplierStatusReq{}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := s.SetSupplierStatus(c.Request.Context(), supplierCaller(c), id, req.Enabled,
		user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, map[bool]string{true: "账号已启用", false: "账号已停用"}[req.Enabled])
}

// SetSubSupplierStatus
//
//	@Summary      子供应商账号启停
//	@Description  总代启停一名名下子供应商（层级 + create_by 双校验）；停用即登录被拒
//	@Tags         nasub-subs
//	@Param        id    path  int                    true  "sys_user id"
//	@Param        body  body  dto.SupplierStatusReq  true  "enabled"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router       /api/v1/nasub/portal/subs/{id}/status [post]
func (e Suppliers) SetSubSupplierStatus(c *gin.Context) {
	s := service.Suppliers{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	req := dto.SupplierStatusReq{}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		e.Error(400, err, "参数不合法")
		return
	}
	caller := supplierCaller(c)
	if err := s.SetSubSupplierStatus(c.Request.Context(), caller.UserID, id, req.Enabled, caller.Username); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, map[bool]string{true: "子供应商已启用", false: "子供应商已停用"}[req.Enabled])
}
