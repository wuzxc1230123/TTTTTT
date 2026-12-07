package apis

import (
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/dto"
)

// Broadcasts 播报（「配置与运维 · 播报管理」页 + 导航栏播报条）：管理员
// 发布/修改/启停/删除的全站公告，登录用户在前台导航栏下方的播报条里按
// 倒序轮播（30 秒切一条）。管理面走 SupplierGuard（后台专用）；取用面
// （active）不挂——工作台的供应商也要看。
type Broadcasts struct {
	api.Api
}

// List
//
//	@Summary      播报清单（分页）
//	@Description  管理面：全部播报（含停用），id 倒序；标题/正文模糊匹配与启用状态过滤
//	@Tags         nasub-broadcasts
//	@Param        keyword    query  string  false  "标题/正文模糊匹配"
//	@Param        status     query  string  false  "enabled / disabled；空 = 全部"
//	@Param        pageIndex  query  int     false  "页码，从 1 起"
//	@Param        pageSize   query  int     false  "每页条数"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/broadcasts [get]
func (e Broadcasts) List(c *gin.Context) {
	s := service.Broadcasts{}
	req := dto.BroadcastGetPageReq{}
	list := make([]dto.BroadcastView, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.List(c.Request.Context(), req, &list, &count); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
}

// Active
//
//	@Summary      生效播报（导航栏播报条）
//	@Description  取用面：启用的播报，id 倒序（最新在前），截在前 50 条；登录即可调
//	@Tags         nasub-broadcasts
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/broadcasts/active [get]
func (e Broadcasts) Active(c *gin.Context) {
	s := service.Broadcasts{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	e.OK(gin.H{"list": s.ListActive(c.Request.Context())}, "ok")
}

// Create
//
//	@Summary      发布播报
//	@Description  标题必填（≤64 字），正文可选（≤255 字）；发布即进播报条队首（id 倒序）
//	@Tags         nasub-broadcasts
//	@Accept       json
//	@Param        body  body  dto.BroadcastControl  true  "title 必填；content 可选"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/broadcasts [post]
func (e Broadcasts) Create(c *gin.Context) {
	s := service.Broadcasts{}
	req := dto.BroadcastControl{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	view, err := s.Create(c.Request.Context(), req, user.GetUserId(c))
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(view, "ok")
}

// Update
//
//	@Summary      修改播报
//	@Description  改标题与正文（启停走 /status）；播报条下一条刷新即取到新文案
//	@Tags         nasub-broadcasts
//	@Accept       json
//	@Param        id    path  int                   true  "播报 id"
//	@Param        body  body  dto.BroadcastControl  true  "title 必填；content 可选"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/broadcasts/{id} [put]
func (e Broadcasts) Update(c *gin.Context) {
	s := service.Broadcasts{}
	id := dto.BroadcastIdReq{}
	req := dto.BroadcastControl{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&id); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := s.Update(c.Request.Context(), id.Id, req, user.GetUserId(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}

// Status
//
//	@Summary      播报启停
//	@Description  停用立即从播报条撤下（active 只取启用的）；启用回到轮播队列原位
//	@Tags         nasub-broadcasts
//	@Accept       json
//	@Param        id    path  int  true  "播报 id"
//	@Param        body  body  object  true  "{ \"enabled\": bool }"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/broadcasts/{id}/status [post]
func (e Broadcasts) Status(c *gin.Context) {
	s := service.Broadcasts{}
	req := dto.BroadcastStatusReq{}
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
	if err := s.SetStatus(c.Request.Context(), req.Id, req.Enabled, user.GetUserId(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}

// Remove
//
//	@Summary      删除播报
//	@Description  软删一条播报（审计留档）；播报条下一轮取用即不再出现
//	@Tags         nasub-broadcasts
//	@Param        id  path  int  true  "播报 id"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/broadcasts/{id} [delete]
func (e Broadcasts) Remove(c *gin.Context) {
	s := service.Broadcasts{}
	id := dto.BroadcastIdReq{}
	if err := e.MakeContext(c).MakeOrm().Bind(&id, nil).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.Remove(c.Request.Context(), id.Id); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}
