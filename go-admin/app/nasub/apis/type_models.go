package apis

import (
	"github.com/gin-gonic/gin"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/dto"
)

type TypeModels struct {
	api.Api
}

// List
//
//	@Summary      可选模型清单
//	@Description  每个供应商类型一行的模型白名单（未配置的类型不出现在列表中）
//	@Tags         nasub-type-models
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/type-models [get]
func (e TypeModels) List(c *gin.Context) {
	s := service.TypeModels{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	out, err := s.List()
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// Save
//
//	@Summary      保存可选模型
//	@Description  upsert 一个供应商类型的模型清单；models 为空即解除限制（删行）；敏感操作、审计留痕
//	@Tags         nasub-type-models
//	@Accept       json
//	@Param        channel_type  path  int                        true  "供应商类型（new-api 渠道号）"
//	@Param        body          body  dto.TypeModelsSaveReq      true  "models：逗号分隔清单"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/type-models/{channel_type} [put]
func (e TypeModels) Save(c *gin.Context) {
	s := service.TypeModels{}
	req := dto.TypeModelsSaveReq{}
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
	if err := s.Save(c.Request.Context(), req, user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}
