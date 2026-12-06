package apis

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/dto"
)

// UserRates 折扣直调的读侧与写侧：管理员在「供应商管理」页按用户查看/
// 设定折扣（此前只能等供应商申请再审批）。三条都挂在 /nasub/users 组
// （SupplierGuard + Audit，见 router/users.go）。设定即落一条已通过记录
// （解析链「最新通过的行生效」），撤销即作废该 (用户, 分组) 全部已通过
// 记录——两者都只影响下一张账（记账时点冻结）。
type UserRates struct {
	api.Api
}

// GetUserRates
//
//	@Summary      用户折扣视图（一个供应商在全部启用分组上的折扣全景）
//	@Description  每启用分组一行：分组折扣 / 当前生效折扣（自己最新通过的申请 > 总代家族 > 分组折扣 > 1）/ 来源（分组价·供应商申请·管理员设定·总代家族）/ 待审批标记；停用分组不列
//	@Tags         nasub-users
//	@Param        id  path  int  true  "供应商 sys_user.id"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router      /api/v1/nasub/users/{id}/rates [get]
func (e UserRates) GetUserRates(c *gin.Context) {
	s := service.RateApplies{}
	uri := dto.UserIdReq{}
	list := make([]dto.UserRateGroupRow, 0)
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&uri); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := s.UserGroups(c.Request.Context(), nasubCaller(c), uri.Id, &list); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(list, "ok")
}

// SetUserRate
//
//	@Summary      设定用户折扣（管理员直调）
//	@Description  对启用分组写一条管理员已通过记录（同 (用户,分组) 的待审批申请自动作废），自下一张每日账单起按该折扣计价；审计留痕
//	@Tags         nasub-users
//	@Accept       json
//	@Param        id    path  int  true  "供应商 sys_user.id"
//	@Param        body  body  dto.UserRateSetReq  true  "{\"groupId\":1,\"rate\":0.8,\"note\":\"备注\"}"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router      /api/v1/nasub/users/{id}/rates [put]
func (e UserRates) SetUserRate(c *gin.Context) {
	s := service.RateApplies{}
	uri := dto.UserIdReq{}
	req := dto.UserRateSetReq{}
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
	if err := s.Grant(c.Request.Context(), nasubCaller(c), uri.Id, req,
		user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "已设定，自下一张账单起生效")
}

// ResetUserRate
//
//	@Summary      恢复用户分组价（撤销特殊折扣）
//	@Description  作废该 (用户,分组) 全部已通过的特殊折扣记录，生效价回落分组折扣（分组价再变自动跟随）；该用户在此分组没有自己的记录时报错（生效值可能是总代家族折扣，需在总代处操作）；只影响下一张账；审计留痕
//	@Tags         nasub-users
//	@Param        id       path  int  true  "供应商 sys_user.id"
//	@Param        groupId  path  int  true  "渠道分组 id"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router      /api/v1/nasub/users/{id}/rates/{groupId} [delete]
func (e UserRates) ResetUserRate(c *gin.Context) {
	s := service.RateApplies{}
	uri := dto.UserIdReq{}
	groupID, err := strconv.Atoi(c.Param("groupId"))
	if err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&uri); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := s.Revoke(c.Request.Context(), nasubCaller(c), uri.Id, groupID,
		user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "已恢复分组价，自下一张账单起生效")
}
