package apis

import (
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/dto"
)

type RateApplies struct {
	api.Api
}

// ListRateApplies
//
//	@Summary      折扣申请列表（后台，分页）
//	@Description  data_scope=1 见全部；否则仅自己创建链上的供应商的申请。状态/账号筛选
//	@Tags         nasub-rates
//	@Param        status       query  int     false  "状态：1 待审批 / 2 已通过 / 3 已驳回 / 4 已作废；0 全部"
//	@Param        username     query  string  false  "申请人账号模糊"
//	@Param        template_id  query  int     false  "模板 id"
//	@Param        pageIndex    query  int     false  "页码，从 1 起"
//	@Param        pageSize     query  int     false  "每页条数"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/rate-applies [get]
func (e RateApplies) ListRateApplies(c *gin.Context) {
	s := service.RateApplies{}
	req := dto.RateAppliesGetPageReq{}
	list := make([]dto.RateApplyView, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.List(c.Request.Context(), nasubCaller(c), req, &list, &count); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
}

// ReviewRateApply
//
//	@Summary      审批折扣申请（通过/驳回）
//	@Description  仅待审批的可处理；通过后自下一张每日账单起按该折扣计价。需 proof（rate.review）
//	@Tags         nasub-rates
//	@Accept       json
//	@Param        id    path  int  true  "申请 id"
//	@Param        body  body  dto.RateApplyReviewReq  true  "{\"action\":\"approve\"|\"reject\"}"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router       /api/v1/nasub/rate-applies/{id}/review [post]
func (e RateApplies) ReviewRateApply(c *gin.Context) {
	s := service.RateApplies{}
	uri := dto.MakeSupplierReq{}
	req := dto.RateApplyReviewReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&uri); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	switch req.Action {
	case "approve", "reject":
	default:
		e.Error(400, nil, "action 须为 approve 或 reject")
		return
	}
	if err := s.Review(c.Request.Context(), uri.Id, req.Action == "approve",
		user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "已审批")
}

// ListOwnRateApplies
//
//	@Summary      我的折扣申请（供应商工作台，分页）
//	@Description  每行带该模板当前的生效折扣（最新通过的申请 > 模板价 > 1）
//	@Tags         nasub-rates
//	@Param        status     query  int  false  "状态筛选；0 全部"
//	@Param        pageIndex  query  int  false  "页码，从 1 起"
//	@Param        pageSize   query  int  false  "每页条数"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/portal/rate-applies [get]
func (e RateApplies) ListOwnRateApplies(c *gin.Context) {
	s := service.RateApplies{}
	req := dto.OwnRateAppliesGetPageReq{}
	list := make([]dto.RateApplyView, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	caller := nasubCaller(c)
	if err := s.Own(c.Request.Context(), caller.UserID, req, &list, &count); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
}

// ListOwnRateTemplates
//
//	@Summary      启用渠道模板的折扣信息（供应商工作台，分页）
//	@Description  名下启用中渠道所挂的模板一行一条：参考折扣（模板价）与当前生效折扣（最新通过的申请 > 总代家族折扣 > 参考折扣 > 1，与账单解析同规则），带启用渠道数与待审批标记；模板名模糊 + 站点筛选
//	@Tags         nasub-rates
//	@Param        template_name  query  string  false  "模板名模糊"
//	@Param        pool_id        query  int     false  "模板所在站点"
//	@Param        pageIndex      query  int     false  "页码，从 1 起"
//	@Param        pageSize       query  int     false  "每页条数"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/portal/rate-applies/templates [get]
func (e RateApplies) ListOwnRateTemplates(c *gin.Context) {
	s := service.RateApplies{}
	req := dto.RateTemplatesGetReq{}
	list := make([]dto.RateApplyTemplateRow, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	caller := nasubCaller(c)
	if err := s.OwnTemplates(c.Request.Context(), caller.UserID, req, &list, &count); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
}

// CreateRateApply
//
//	@Summary      发起折扣申请（按模板）
//	@Description  仅供应商；模板须是申请人渠道在用的；同模板再次提交时自动作废旧的待审批申请，仅保留最新一条待审核
//	@Tags         nasub-rates
//	@Accept       json
//	@Param        body  body  dto.RateApplyCreateReq  true  "模板/折扣/说明"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router       /api/v1/nasub/portal/rate-applies [post]
func (e RateApplies) CreateRateApply(c *gin.Context) {
	s := service.RateApplies{}
	req := dto.RateApplyCreateReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	caller := nasubCaller(c)
	id, voided, err := s.Create(c.Request.Context(), caller.UserID, caller.Username, req)
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	msg := "申请已提交，等待管理员审批"
	if voided > 0 {
		msg = "新申请已提交，之前的待审批申请已自动作废"
	}
	e.OK(gin.H{"id": id, "voided": voided}, msg)
}
