package apis

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/dto"
)

// Settlements 结算（「配置与运维 · 结算记录」页 + 供应商管理页行上的
// 「结算」弹窗 + 工作台「结算记录」页）：worker 每日按天按模型自动出账的
// 账单（只承载消耗）；「结算」是管理端写操作——勾选未结账单按汇率落结算
// 单（母表+子表）。后台端点：全库清单/单供应商清单/账单明细/结算/结算单
// 视图/结算单修改；工作台端点（供应商与子代理同一入口，各自一本账）：调
// 用者自己的清单/明细，行上带各自的结算字段。
type Settlements struct {
	api.Api
}

// List
//
//	@Summary      结算账单清单（分页，全库）
//	@Description  按天按模型自动出账的日账单；供应商关键字模糊匹配、账单日范围（含端点）、结算状态过滤，合计覆盖全部筛选行
//	@Tags         nasub-settlements
//	@Param        keyword    query  string  false  "供应商用户名/昵称模糊匹配"
//	@Param        start      query  string  false  "账单日起（2006-01-02，含）"
//	@Param        end        query  string  false  "账单日止（2006-01-02，含）"
//	@Param        settled    query  bool    false  "结算状态（true=已结算 false=未结算，缺省=不限）"
//	@Param        pageIndex  query  int     false  "页码，从 1 起"
//	@Param        pageSize   query  int     false  "每页条数"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/settlements [get]
func (e Settlements) List(c *gin.Context) {
	s := service.Settlements{}
	req := dto.SettlementGetPageReq{}
	out := dto.SettlementPage{}
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.List(c.Request.Context(), req, &out); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// SupplierSettlements
//
//	@Summary      一个供应商的结算账单（分页，家族口径）
//	@Description  供应商管理页行上「结算」/「结算记录」弹窗的数据源：该供应商与名下子供应商的账单一起列（行上带归属）；同全库清单的日期过滤与合计；settled 收窄结算状态（「结算」弹窗传 false 只办未结，缺省 = 不限）
//	@Tags         nasub-settlements
//	@Param        id        path  int     true  "sys_user id（供应商）"
//	@Param        start     query string  false  "账单日起（2006-01-02，含）"
//	@Param        end       query string  false  "账单日止（2006-01-02，含）"
//	@Param        settled   query bool    false  "结算状态（true=已结算 false=未结算，缺省=不限）"
//	@Param        pageIndex query int     false  "页码，从 1 起"
//	@Param        pageSize  query int     false  "每页条数"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/suppliers/{id}/settlements [get]
func (e Settlements) SupplierSettlements(c *gin.Context) {
	s := service.Settlements{}
	req := dto.SupplierSettlementGetPageReq{}
	out := dto.SettlementPage{}
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	// 后台结算面按家族出：该供应商与名下子供应商的账单一起列（行上带归
	// 属），结算时按归属各自落单。settled 透传给服务层（nil = 不限）：
	// 「结算」弹窗传 false 只办未结，「结算记录」弹窗按状态筛。
	if err := s.ListForSupplier(c.Request.Context(), req.Id, dto.SettlementGetPageReq{
		Pagination: req.Pagination, Start: req.Start, End: req.End, Settled: req.Settled,
	}, &out, true); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// Items
//
//	@Summary      一张账单的逐模型明细
//	@Description  模型/用量/加权有效折扣/结算金额，金额降序
//	@Tags         nasub-settlements
//	@Param        id  path  int  true  "账单 id"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/settlements/{id}/items [get]
func (e Settlements) Items(c *gin.Context) {
	s := service.Settlements{}
	req := dto.SettlementIdReq{}
	out := make([]dto.SettlementItemView, 0)
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := s.Items(c.Request.Context(), req.Id, &out); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// BillUsages
//
//	@Summary      一张账单的用量下钻
//	@Description  该账单日里「站点 × 渠道 × 模型」的消耗明细（哪个渠道的哪个模型刷了多少用量）；日志保留 30 天
//	@Tags         nasub-settlements
//	@Param        id  path  int  true  "账单 id"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/settlements/{id}/usages [get]
func (e Settlements) BillUsages(c *gin.Context) {
	s := service.Settlements{}
	req := dto.SettlementIdReq{}
	out := make([]dto.SettlementBillUsageView, 0)
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := s.BillUsages(c.Request.Context(), req.Id, &out); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// PortalBillUsages
//
//	@Summary      我的账单用量下钻（工作台）
//	@Description  只能看自己的账单；同后台用量下钻的口径
//	@Tags         nasub-settlements
//	@Param        id  path  int  true  "账单 id"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/portal/settlements/{id}/usages [get]
func (e Settlements) PortalBillUsages(c *gin.Context) {
	s := service.Settlements{}
	req := dto.SettlementIdReq{}
	out := make([]dto.SettlementBillUsageView, 0)
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := s.PortalBillUsages(c.Request.Context(), user.GetUserId(c), req.Id, &out); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// PortalSettlements
//
//	@Summary      我的结算账单（工作台，分页）
//	@Description  调用者自己的日账单（供应商与子代理同一入口）；同后台清单的日期过滤与合计，可见面服务端写死
//	@Tags         nasub-settlements
//	@Param        start     query string  false  "账单日起（2006-01-02，含）"
//	@Param        end       query string  false  "账单日止（2006-01-02，含）"
//	@Param        pageIndex query int     false  "页码，从 1 起"
//	@Param        pageSize  query int     false  "每页条数"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/portal/settlements [get]
func (e Settlements) PortalSettlements(c *gin.Context) {
	s := service.Settlements{}
	req := dto.PortalSettlementGetPageReq{}
	out := dto.SettlementPage{}
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.PortalList(c.Request.Context(), user.GetUserId(c), dto.SettlementGetPageReq{
		Pagination: req.Pagination, Start: req.Start, End: req.End,
	}, &out); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// PortalItems
//
//	@Summary      我的账单逐模型明细（工作台）
//	@Description  只能看自己的账单（别人的一律按不存在回）；模型/用量/加权有效折扣/结算金额，金额降序
//	@Tags         nasub-settlements
//	@Param        id  path  int  true  "账单 id"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/portal/settlements/{id}/items [get]
func (e Settlements) PortalItems(c *gin.Context) {
	s := service.Settlements{}
	req := dto.SettlementIdReq{}
	out := make([]dto.SettlementItemView, 0)
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := s.PortalItems(c.Request.Context(), user.GetUserId(c), req.Id, &out); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// MarkSettled → Settle（结算单重设计，1854000000000）：勾选未结账单按汇
// 率落结算单，旧锚点端点随迁移退场。

// Settle
//
//	@Summary      结算（勾选未结账单落结算单）
//	@Description  把供应商名下勾选的未结账单落成一张结算单（母表 + 逐模型子表）：结算金额 = 汇率 × 用量 × 折扣（逐模型计算，可手改最终金额），带备注；覆盖账单回填 settlement_id。所选账单须全部存在、属于该供应商且未结算；汇率 > 0
//	@Tags         nasub-settlements
//	@Accept       application/json
//	@Param        body  body  dto.SettlementSettleReq  true  "供应商、勾选的账单、汇率、结算金额、备注"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/settlements/settle [post]
func (e Settlements) Settle(c *gin.Context) {
	s := service.Settlements{}
	req := dto.SettlementSettleReq{}
	out := dto.SettlementOrderView{}
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.JSON).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.Settle(c.Request.Context(), req.SupplierUserId, req.BillIds,
		req.ExchangeRate, req.Amount, req.Remark, user.GetUserId(c), &out); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// OrderList
//
//	@Summary      结算单清单（分页，只显示已结算的数据）
//	@Description  每行一次「结算」动作的母表口径（供应商/结算到哪天/覆盖账单数/用量合计/汇率/结算金额/备注/经手人）；供应商关键字模糊匹配、「结算到哪天」范围（含端点）过滤，supplierUserId 收窄到该供应商（结算日志）；合计覆盖全部筛选行；明细走单查
//	@Tags         nasub-settlements
//	@Param        keyword       query string false "供应商用户名/昵称模糊匹配"
//	@Param        start         query string false "结算到哪天起（2006-01-02，含）"
//	@Param        end           query string false "结算到哪天止（2006-01-02，含）"
//	@Param        supplierUserId query int    false "收窄到该供应商（0 = 不限）"
//	@Param        pageIndex     query int    false "页码，从 1 起"
//	@Param        pageSize      query int    false "每页条数"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/settlements/orders [get]
func (e Settlements) OrderList(c *gin.Context) {
	s := service.Settlements{}
	req := dto.SettlementOrderGetPageReq{}
	out := dto.SettlementOrderPage{}
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.ListOrders(c.Request.Context(), req, &out); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// Order
//
//	@Summary      一张结算单的完整视图
//	@Description  母表（结算到哪天/覆盖账单数/用量合计/汇率/结算金额/备注/经手人）+ 关联账单清单（哪几天的账、各耗多少）+ 逐模型子表（用量/折扣/结算金额，金额降序）
//	@Tags         nasub-settlements
//	@Param        id  path  int  true  "结算单 id"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/settlements/orders/{id} [get]
func (e Settlements) Order(c *gin.Context) {
	s := service.Settlements{}
	req := dto.SettlementOrderIdReq{}
	out := dto.SettlementOrderView{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := s.Order(c.Request.Context(), req.Id, &out); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// UpdateOrder
//
//	@Summary      修改结算单（汇率/结算金额/备注）
//	@Description  只改母表的汇率、结算金额与备注：汇率变更时子表金额按新汇率重算（用量与折扣是账单事实快照，不动）；结算金额收最终值（改汇率时前端预填新计算合计、可手改）。覆盖的账单与用量快照不在修改范围
//	@Tags         nasub-settlements
//	@Accept       application/json
//	@Param        id    path  int                          true  "结算单 id"
//	@Param        body  body  dto.SettlementOrderUpdateReq  true  "汇率、结算金额、备注"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/settlements/orders/{id} [put]
func (e Settlements) UpdateOrder(c *gin.Context) {
	s := service.Settlements{}
	req := dto.SettlementOrderUpdateReq{}
	out := dto.SettlementOrderView{}
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.JSON).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	uri := dto.SettlementOrderIdReq{}
	if err := c.ShouldBindUri(&uri); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := s.UpdateOrder(c.Request.Context(), uri.Id,
		req.ExchangeRate, req.Amount, req.Remark, &out); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// RecomputeDay
//
//	@Summary      重算这一天（全量、幂等）
//	@Description  对该账单日（UTC）全量重算：值不变不写。默认沿用出账时的折扣快照（数据修复口径）；reprice=true 按当前规则重算单价。只能重算已出账的日子（≤ 昨天）；不经日志就绪闸门——运维点名要的就是当下这份账
//	@Tags         nasub-settlements
//	@Accept       application/json
//	@Param        body  body  dto.SettlementRecomputeReq  true  "账单日与是否按当前折扣重算"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/settlements/recompute [post]
func (e Settlements) RecomputeDay(c *gin.Context) {
	s := service.Settlements{}
	req := dto.SettlementRecomputeReq{}
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.JSON).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	// 只能重算已出账的日子：今天/未来没有账可谈（UTC 口径，字符串序即日
	// 期序）。RunDaily 只兜底格式校验，这里挡语义。
	if _, _, err := service.SettlementDayRange(req.BillDate); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	nowT := time.Now().UTC()
	yesterday := time.Date(nowT.Year(), nowT.Month(), nowT.Day(), 0, 0, 0, 0, time.UTC).
		AddDate(0, 0, -1).Format("2006-01-02")
	if req.BillDate > yesterday {
		e.Error(400, nil, "只能重算已出账的日子（最晚 "+yesterday+"）")
		return
	}
	n, err := s.RunDaily(c.Request.Context(), req.BillDate, "手动:"+user.GetUserName(c), req.Reprice)
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(dto.SettlementRecomputeView{Written: n}, "ok")
}
