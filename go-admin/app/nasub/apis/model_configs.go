package apis

import (
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/dto"
)

// ModelConfigs 模型配置（「配置与运维 · 模型配置」页）：渠道类型 → 可选
// 模型的目录，给上号等场景提示哪些渠道可以选哪些模型。管理面走
// SupplierGuard（后台专用）；目录只有批量添加与批量启停两种写操作，
// 不做删除——误加的模型停用即可。
type ModelConfigs struct {
	api.Api
}

// List
//
//	@Summary      模型清单（分页）
//	@Description  管理面：渠道类型下的模型目录，模型名升序；模型名模糊匹配与启用状态过滤
//	@Tags         nasub-model-configs
//	@Param        channelType  query  string  false  "渠道类型精确过滤；空 = 全部类型"
//	@Param        keyword      query  string  false  "模型名模糊匹配"
//	@Param        status       query  string  false  "enabled / disabled；空 = 全部"
//	@Param        pageIndex    query  int     false  "页码，从 1 起"
//	@Param        pageSize     query  int     false  "每页条数"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/model-configs [get]
func (e ModelConfigs) List(c *gin.Context) {
	s := service.ModelConfigs{}
	req := dto.ModelConfigGetPageReq{}
	list := make([]dto.ModelConfigView, 0)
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

// BatchAdd
//
//	@Summary      批量添加模型
//	@Description  一个渠道类型下加一组模型名（多行文本拆来）：请求内去重、已存在跳过，回执带 added/skipped
//	@Tags         nasub-model-configs
//	@Accept       json
//	@Param        body  body  dto.ModelConfigBatchAddReq  true  "channelType 必须在白名单内；names 去重后一批至多 100 个"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/model-configs [post]
func (e ModelConfigs) BatchAdd(c *gin.Context) {
	s := service.ModelConfigs{}
	req := dto.ModelConfigBatchAddReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	view, err := s.BatchAdd(c.Request.Context(), req, user.GetUserId(c))
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(view, "ok")
}

// Status
//
//	@Summary      模型批量启停
//	@Description  ids 非空，行内启停 = ids 只有一个；停用即从可选名单撤下
//	@Tags         nasub-model-configs
//	@Accept       json
//	@Param        body  body  dto.ModelConfigStatusReq  true  "{ \"ids\": [1], \"enabled\": false }"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/model-configs/status [post]
func (e ModelConfigs) Status(c *gin.Context) {
	s := service.ModelConfigs{}
	req := dto.ModelConfigStatusReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := s.SetStatus(c.Request.Context(), req.Ids, req.Enabled, user.GetUserId(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}
