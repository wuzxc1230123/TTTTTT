package apis

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/dto"
)

type Templates struct {
	api.Api
}

// GetPage
//
//	@Summary      模板列表
//	@Description  服务端分页 + 名称/站点/状态过滤（默认仅启用）
//	@Tags         nasub-templates
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/templates [get]
func (e Templates) GetPage(c *gin.Context) {
	s := service.Templates{}
	req := dto.TemplateGetPageReq{}
	list := make([]dto.TemplateView, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.GetPage(&req, &list, &count); err != nil {
		e.Error(500, err, "获取模板列表失败")
		return
	}
	e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
}

// Get
//
//	@Summary      模板详情
//	@Tags         nasub-templates
//	@Param        id  path  int  true  "模板 id"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/templates/{id} [get]
func (e Templates) Get(c *gin.Context) {
	s := service.Templates{}
	req := dto.TemplateGetReq{}
	var out dto.TemplateView
	if err := e.MakeContext(c).MakeOrm().Bind(&req, nil).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.Get(req.Id, &out); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// Insert
//
//	@Summary      新建模板
//	@Description  extra 白名单校验；pool_ids 有序且须存在
//	@Tags         nasub-templates
//	@Accept       json
//	@Param        body  body  dto.TemplateControl  true  "模板表单"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/templates [post]
func (e Templates) Insert(c *gin.Context) {
	s := service.Templates{}
	req := dto.TemplateControl{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	id, err := s.Insert(c.Request.Context(), req, user.GetUserId(c), user.GetUserName(c))
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(gin.H{"id": id}, "新建模板成功")
}

// Update
//
//	@Summary      修改模板
//	@Description  站点顺序变更仅影响新投放（设计 B3）
//	@Tags         nasub-templates
//	@Accept       json
//	@Param        id    path  int                  true  "模板 id"
//	@Param        body  body  dto.TemplateControl  true  "模板表单"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/templates/{id} [put]
func (e Templates) Update(c *gin.Context) {
	s := service.Templates{}
	req := dto.TemplateUpdateReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := c.ShouldBindJSON(&req.TemplateControl); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := s.Update(c.Request.Context(), req, user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "修改模板成功")
}

// Remove
//
//	@Summary      删除模板
//	@Description  渠道的模板引用置空，投放不受影响
//	@Tags         nasub-templates
//	@Param        id  path  int  true  "模板 id"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/templates/{id} [delete]
func (e Templates) Remove(c *gin.Context) {
	s := service.Templates{}
	req := dto.TemplateDeleteReq{}
	if err := e.MakeContext(c).MakeOrm().Bind(&req, nil).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.Remove(c.Request.Context(), req.Id, user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}

var _ = strconv.Itoa

// Status
//
//	@Summary      快捷启停模板
//	@Description  状态开关（参考站点管理），需一次性 proof
//	@Tags         nasub-templates
//	@Param        id    path  int                    true  "模板 id"
//	@Param        body  body  dto.TemplateStatusReq  true  "enabled"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/templates/{id}/status [put]
func (e Templates) Status(c *gin.Context) {
	s := service.Templates{}
	req := dto.TemplateStatusReq{}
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
