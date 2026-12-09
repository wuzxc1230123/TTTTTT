package apis

import (
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/dto"
)

// SubSuppliers 子供应商管理：固定挂默认「子供应商」角色的后台登录账号。
// 凭据永不回显。两个门两套口径：管理端（/nasub/sub-suppliers，「配置与运
// 维 · 子供应商管理」页）全量——**所有人的**子供应商（供应商在工作台建
// 的名下账号全列出来，creatorUsername 标归属），编辑/启停同样覆盖全量；
// 工作台（/nasub/portal/sub-suppliers）自建——只看/只管自己创建的，创建
// 的唯一入口也在这边（SupplierGuard 挡供应商；Workbench+Active 挡无档案
// 与停用账号）。
type SubSuppliers struct {
	api.Api
}

// Create 工作台创建子供应商：供应商给名下添一个登录账号（固定挂默认「子
// 供应商」角色、折扣分组继承创建者）。仅挂在 /nasub/portal/sub-suppliers——
// 管理端没有创建入口。
//
//	@Summary      创建子供应商（工作台）
//	@Description  调用者须有供应商档案且不是子供应商；账号固定挂「子供应商」角色、继承折扣分组
//	@Tags         nasub-sub-suppliers
//	@Accept       json
//	@Param        body  body  dto.SubSupplierCreateReq  true  "username/password 必填，nickName 可空"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/portal/sub-suppliers [post]
func (e SubSuppliers) Create(c *gin.Context) {
	s := service.SubSuppliers{}
	req := dto.SubSupplierCreateReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	view, err := s.Create(c.Request.Context(), user.GetUserId(c), req)
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(view, "ok")
}

// List 管理端全量清单：**所有人的**子供应商（不看 create_by），每行带
// creatorUsername 标归属。仅挂在 /nasub/sub-suppliers。
//
//	@Summary      子供应商清单（管理端，全量分页）
//	@Description  所有挂着默认「子供应商」角色的账号（谁创建的都列，creatorUsername 标归属）；用户名/昵称模糊匹配与状态过滤
//	@Tags         nasub-sub-suppliers
//	@Param        keyword    query  string  false  "用户名/昵称模糊匹配"
//	@Param        status     query  string  false  "2 启用 / 1 停用；空 = 全部"
//	@Param        pageIndex  query  int     false  "页码，从 1 起"
//	@Param        pageSize   query  int     false  "每页条数"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/sub-suppliers [get]
func (e SubSuppliers) List(c *gin.Context) {
	s := service.SubSuppliers{}
	req := dto.SubSupplierGetPageReq{}
	list := make([]dto.SubSupplierView, 0)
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

// PortalList 工作台清单：只列当前调用者创建的子供应商。仅挂在
// /nasub/portal/sub-suppliers。
//
//	@Summary      子供应商清单（工作台，自建分页）
//	@Description  仅当前调用者创建、挂着默认「子供应商」角色的账号；用户名/昵称模糊匹配与状态过滤
//	@Tags         nasub-sub-suppliers
//	@Param        keyword    query  string  false  "用户名/昵称模糊匹配"
//	@Param        status     query  string  false  "2 启用 / 1 停用；空 = 全部"
//	@Param        pageIndex  query  int     false  "页码，从 1 起"
//	@Param        pageSize   query  int     false  "每页条数"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/portal/sub-suppliers [get]
func (e SubSuppliers) PortalList(c *gin.Context) {
	s := service.SubSuppliers{}
	req := dto.SubSupplierGetPageReq{}
	list := make([]dto.SubSupplierView, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.ListMine(c.Request.Context(), req, user.GetUserId(c), &list, &count); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
}

// Update 管理端编辑（全量口径）：谁建的子供应商都能改。仅挂在
// /nasub/sub-suppliers。
//
//	@Summary      编辑子供应商（管理端）
//	@Description  昵称与密码（留空不改）；用户名与角色不可改；覆盖全部子供应商（不限创建者）
//	@Tags         nasub-sub-suppliers
//	@Accept       json
//	@Param        id    path  int                      true  "子供应商 id"
//	@Param        body  body  dto.SubSupplierUpdateReq  true  "password 留空 = 不修改"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/sub-suppliers/{id} [put]
func (e SubSuppliers) Update(c *gin.Context) {
	s := service.SubSuppliers{}
	req := dto.SubSupplierUpdateReq{}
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
	view, err := s.Update(c.Request.Context(), req.Id, req)
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(view, "ok")
}

// PortalUpdate 工作台编辑：仅限自己创建的子供应商。仅挂在
// /nasub/portal/sub-suppliers。
//
//	@Summary      编辑子供应商（工作台）
//	@Description  昵称与密码（留空不改）；用户名与角色不可改；仅限自己创建的子供应商
//	@Tags         nasub-sub-suppliers
//	@Accept       json
//	@Param        id    path  int                      true  "子供应商 id"
//	@Param        body  body  dto.SubSupplierUpdateReq  true  "password 留空 = 不修改"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/portal/sub-suppliers/{id} [put]
func (e SubSuppliers) PortalUpdate(c *gin.Context) {
	s := service.SubSuppliers{}
	req := dto.SubSupplierUpdateReq{}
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
	view, err := s.UpdateMine(c.Request.Context(), req.Id, req, user.GetUserId(c))
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(view, "ok")
}

// Status 管理端启停（全量口径）：谁建的子供应商都能停/启。仅挂在
// /nasub/sub-suppliers。
//
//	@Summary      子供应商启停（管理端）
//	@Description  停用后框架登录链直接拒登（旧 JWT 由 ActiveGuard 挡住）；覆盖全部子供应商（不限创建者）
//	@Tags         nasub-sub-suppliers
//	@Accept       json
//	@Param        id    path  int  true  "子供应商 id"
//	@Param        body  body  object  true  "{ \"enabled\": bool }"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/sub-suppliers/{id}/status [post]
func (e SubSuppliers) Status(c *gin.Context) {
	s := service.SubSuppliers{}
	req := dto.SubSupplierStatusReq{}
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
	if err := s.SetStatus(c.Request.Context(), req.Id, req.Enabled); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}

// PortalStatus 工作台启停：仅限自己创建的子供应商。仅挂在
// /nasub/portal/sub-suppliers。
//
//	@Summary      子供应商启停（工作台）
//	@Description  停用后框架登录链直接拒登（旧 JWT 由 ActiveGuard 挡住）；仅限自己创建的子供应商
//	@Tags         nasub-sub-suppliers
//	@Accept       json
//	@Param        id    path  int  true  "子供应商 id"
//	@Param        body  body  object  true  "{ \"enabled\": bool }"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/portal/sub-suppliers/{id}/status [post]
func (e SubSuppliers) PortalStatus(c *gin.Context) {
	s := service.SubSuppliers{}
	req := dto.SubSupplierStatusReq{}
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
	if err := s.SetStatusMine(c.Request.Context(), req.Id, req.Enabled, user.GetUserId(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}
