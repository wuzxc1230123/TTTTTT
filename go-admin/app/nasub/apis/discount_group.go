package apis

import (
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/dto"
)

// DiscountGroups 折扣分组（「配置与运维 · 折扣分组」页）：命名的逐模型
// 折扣目录。管理面走 SupplierGuard（后台专用）；折扣项在明细端点上整批
// 进退（后保存者为准），不走逐行增删。
type DiscountGroups struct {
	api.Api
}

// List
//
//	@Summary      折扣分组清单（分页）
//	@Description  管理面：分组名称与启停状态，id 正序；名称模糊匹配与启用状态过滤
//	@Tags         nasub-discount-groups
//	@Param        name        query  string  false  "分组名称模糊匹配"
//	@Param        status      query  string  false  "enabled / disabled；空 = 全部"
//	@Param        pageIndex   query  int     false  "页码，从 1 起"
//	@Param        pageSize    query  int     false  "每页条数"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/discount-groups [get]
func (e DiscountGroups) List(c *gin.Context) {
	s := service.DiscountGroup{}
	req := dto.DiscountGroupGetPageReq{}
	list := make([]dto.DiscountGroupView, 0)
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

// Create
//
//	@Summary      新建折扣分组
//	@Description  只收名字，启用出厂；重名拒绝
//	@Tags         nasub-discount-groups
//	@Accept       json
//	@Param        body  body  dto.DiscountGroupControl  true  "分组表单"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/discount-groups [post]
func (e DiscountGroups) Create(c *gin.Context) {
	s := service.DiscountGroup{}
	req := dto.DiscountGroupControl{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	view, err := s.Create(c.Request.Context(), req, user.GetUserId(c), user.GetUserName(c))
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(view, "ok")
}

// Update
//
//	@Summary      修改折扣分组
//	@Description  改分组名；启停与折扣项各自走独立端点
//	@Tags         nasub-discount-groups
//	@Accept       json
//	@Param        id    path  int                       true  "分组 id"
//	@Param        body  body  dto.DiscountGroupControl  true  "分组表单"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/discount-groups/{id} [put]
func (e DiscountGroups) Update(c *gin.Context) {
	s := service.DiscountGroup{}
	id := dto.DiscountGroupIdReq{}
	req := dto.DiscountGroupControl{}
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
	if err := s.Update(c.Request.Context(), id.Id, req, user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}

// Status
//
//	@Summary      折扣分组启停
//	@Description  停用即整组退出选用范围，折扣项原样保留
//	@Tags         nasub-discount-groups
//	@Accept       json
//	@Param        id    path  int     true  "分组 id"
//	@Param        body  body  object  true  "{ \"enabled\": bool }"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/discount-groups/{id}/status [post]
func (e DiscountGroups) Status(c *gin.Context) {
	s := service.DiscountGroup{}
	req := dto.DiscountGroupStatusReq{}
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
	if err := s.SetStatus(c.Request.Context(), req.Id, req.Enabled, user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}

// Details
//
//	@Summary      折扣分组明细
//	@Description  「渠道类型 → 模型 → 折扣」并集清单：组内已设折扣的项在前（带 rate），模型目录启用项补后，rate = null 即无折扣
//	@Tags         nasub-discount-groups
//	@Param        id  path  int  true  "分组 id"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/discount-groups/{id}/details [get]
func (e DiscountGroups) Details(c *gin.Context) {
	s := service.DiscountGroup{}
	id := dto.DiscountGroupIdReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&id); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	view, err := s.Details(c.Request.Context(), id.Id)
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(view, "ok")
}

// SaveDetails
//
//	@Summary      保存折扣分组明细
//	@Description  整批替换（后保存者为准）：items 只收设了折扣的项，未出现的 (渠道类型, 模型) 即被清除，空集 = 清空整组
//	@Tags         nasub-discount-groups
//	@Accept       json
//	@Param        id    path  int                              true  "分组 id"
//	@Param        body  body  dto.DiscountGroupDetailsSaveReq  true  "折扣项集合"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/discount-groups/{id}/details [put]
func (e DiscountGroups) SaveDetails(c *gin.Context) {
	s := service.DiscountGroup{}
	id := dto.DiscountGroupIdReq{}
	req := dto.DiscountGroupDetailsSaveReq{}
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
	if err := s.SaveDetails(c.Request.Context(), id.Id, req.Items, user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}
