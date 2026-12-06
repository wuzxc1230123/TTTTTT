package apis

import (
	"github.com/gin-gonic/gin"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/dto"
)

type ChannelGroups struct {
	api.Api
}

// List
//
//	@Summary      渠道分组清单
//	@Description  全部分组一行一条（无分页）：分组名、结算折扣、组内渠道类型、可用模型范围（空 = 不限制）
//	@Tags         nasub-channel-groups
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channel-groups [get]
func (e ChannelGroups) List(c *gin.Context) {
	s := service.ChannelGroups{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	out, err := s.List(c.Request.Context())
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// Create
//
//	@Summary      新建渠道分组
//	@Description  把若干渠道类型归入一个具名分组，共用结算折扣并限定可用模型范围（类型不得与其他分组冲突）；敏感操作、审计留痕
//	@Tags         nasub-channel-groups
//	@Accept       json
//	@Param        body  body  dto.ChannelGroupSaveReq  true  "name/settleRate/typeIds/models"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channel-groups [post]
func (e ChannelGroups) Create(c *gin.Context) {
	s := service.ChannelGroups{}
	req := dto.ChannelGroupSaveReq{}
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := e.MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.Create(c.Request.Context(), req, user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}

// Update
//
//	@Summary      保存渠道分组
//	@Description  更新分组名/折扣/成员类型/模型范围（成员先清后插，类型冲突整单拒绝）；敏感操作、审计留痕
//	@Tags         nasub-channel-groups
//	@Accept       json
//	@Param        id    path  int                      true  "分组 id"
//	@Param        body  body  dto.ChannelGroupSaveReq  true  "name/settleRate/typeIds/models"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channel-groups/{id} [put]
func (e ChannelGroups) Update(c *gin.Context) {
	s := service.ChannelGroups{}
	req := dto.ChannelGroupIdReq{}
	body := dto.ChannelGroupSaveReq{}
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := e.MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.Update(c.Request.Context(), req, body, user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}

// Status
//
//	@Summary      快捷启停分组
//	@Description  状态开关（参考模板管理）：停用整组视同未分组，敏感操作、审计留痕
//	@Tags         nasub-channel-groups
//	@Param        id    path  int                           true  "分组 id"
//	@Param        body  body  dto.ChannelGroupStatusReq     true  "enabled"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channel-groups/{id}/status [put]
func (e ChannelGroups) Status(c *gin.Context) {
	s := service.ChannelGroups{}
	req := dto.ChannelGroupStatusReq{}
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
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
	if err := e.MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.SetEnabled(c.Request.Context(), req, user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}

// Remove
//
//	@Summary      删除渠道分组
//	@Description  删除分组，组内类型回到未分组态（折扣面价 1、模型可选按类型白名单）；敏感操作、审计留痕
//	@Tags         nasub-channel-groups
//	@Param        id  path  int  true  "分组 id"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channel-groups/{id} [delete]
func (e ChannelGroups) Remove(c *gin.Context) {
	s := service.ChannelGroups{}
	req := dto.ChannelGroupIdReq{}
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := e.MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.Remove(c.Request.Context(), req, user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}
