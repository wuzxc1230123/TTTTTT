package apis

import (
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/dto"
)

// Suppliers 供应商管理（「配置与运维 · 供应商管理」页）：管理员创建的
// 后台登录账号，固定挂默认「供应商」角色，创建时必选折扣分组。清单硬限
// 当前调用者创建的账号（父子链接 = sys_user.create_by），凭据永不回显。
type Suppliers struct {
	api.Api
}

// List
//
//	@Summary      供应商清单（分页）
//	@Description  仅当前管理员创建、挂着默认「供应商」角色的账号；用户名/昵称模糊匹配与状态过滤
//	@Tags         nasub-suppliers
//	@Param        keyword    query  string  false  "用户名/昵称模糊匹配"
//	@Param        status     query  string  false  "2 启用 / 1 停用；空 = 全部"
//	@Param        pageIndex  query  int     false  "页码，从 1 起"
//	@Param        pageSize   query  int     false  "每页条数"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/suppliers [get]
func (e Suppliers) List(c *gin.Context) {
	s := service.Suppliers{}
	req := dto.SupplierGetPageReq{}
	list := make([]dto.SupplierView, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.List(c.Request.Context(), req, user.GetUserId(c), &list, &count); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
}

// Create
//
//	@Summary      创建供应商
//	@Description  角色固定默认「供应商」；折扣分组必选；档案（Level 1 + 分组绑定）随账号落库；可登录后台；父链接 = create_by；状态直接启用
//	@Tags         nasub-suppliers
//	@Accept       json
//	@Param        body  body  dto.SupplierCreateReq  true  "username/password/discountGroupId 必填"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/suppliers [post]
func (e Suppliers) Create(c *gin.Context) {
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
	view, err := s.Create(c.Request.Context(), req, user.GetUserId(c))
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(view, "ok")
}

// Update
//
//	@Summary      编辑供应商
//	@Description  昵称与密码（留空不改）；折扣分组可换（须存在且启用）；用户名与角色不可改；仅限自己创建的供应商
//	@Tags         nasub-suppliers
//	@Accept       json
//	@Param        id    path  int                      true  "供应商 id"
//	@Param        body  body  dto.SupplierUpdateReq  true  "password 留空 = 不修改"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/suppliers/{id} [put]
func (e Suppliers) Update(c *gin.Context) {
	s := service.Suppliers{}
	req := dto.SupplierUpdateReq{}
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
	view, err := s.Update(c.Request.Context(), req.Id, req, user.GetUserId(c))
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(view, "ok")
}

// Status
//
//	@Summary      供应商启停
//	@Description  停用后框架登录链直接拒登（旧 JWT 由 ActiveGuard 挡住）
//	@Tags         nasub-suppliers
//	@Accept       json
//	@Param        id    path  int  true  "供应商 id"
//	@Param        body  body  object  true  "{ \"enabled\": bool }"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/suppliers/{id}/status [post]
func (e Suppliers) Status(c *gin.Context) {
	s := service.Suppliers{}
	req := dto.SupplierStatusReq{}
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
