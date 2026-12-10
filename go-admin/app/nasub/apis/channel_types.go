package apis

import (
	"github.com/gin-gonic/gin"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/dto"
)

// ChannelTypes 渠道分类目录（「配置与运维 · 渠道分类」页）：nasub 内部
// 分类学的唯一维护面——模型配置按分类挂模型名单，站点推送规则按分类一
// 行。管理面走 SupplierGuard（后台专用）；只有新建、改名/补类型码、启停
// 三种写操作，不做删除——被模型名单与站点规则行引用的分类停用即撤下。
type ChannelTypes struct {
	api.Api
}

// List
//
//	@Summary      渠道分类清单
//	@Description  全部分类（启用 + 停用），按 sort,id 排序；模型配置菜单、站点推送规则与管理页共用。上传页的分类候选不走这里（SupplierGuard 挡供应商）——工作台走 GET /nasub/upload-options；工作台「密钥管理」页的分类筛选（全量目录）走 GET /nasub/channel-type-options，挂的是同一个处理器
//	@Tags         nasub-channel-types
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channel-types [get]
func (e ChannelTypes) List(c *gin.Context) {
	s := service.ChannelTypes{}
	list := make([]dto.ChannelTypeView, 0)
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.List(c.Request.Context(), &list); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	// data 直接是数组（目录小而稳定，消费方一次拉全量；同 /api/v1/menu 的
	// 非分页形态）
	e.OK(list, "ok")
}

// Add
//
//	@Summary      新建渠道分类
//	@Description  value 小写字母开头只含小写字母/数字/下划线且唯一，创建后锁定；sort 排到目录末尾
//	@Tags         nasub-channel-types
//	@Accept       json
//	@Param        body  body  dto.ChannelTypeControl  true  "value + name"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channel-types [post]
func (e ChannelTypes) Add(c *gin.Context) {
	s := service.ChannelTypes{}
	req := dto.ChannelTypeControl{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	view, err := s.Add(c.Request.Context(), req, user.GetUserId(c))
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(view, "ok")
}

// Update
//
//	@Summary      修改渠道分类
//	@Description  只改显示名与 new-api 类型码；value 是稳定标识，创建后锁定
//	@Tags         nasub-channel-types
//	@Accept       json
//	@Param        id    path  int                      true  "分类 id"
//	@Param        body  body  dto.ChannelTypeControl   true  "name + newApiType"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channel-types/{id} [put]
func (e ChannelTypes) Update(c *gin.Context) {
	s := service.ChannelTypes{}
	req := dto.ChannelTypeControl{}
	id := dto.ChannelTypeIdReq{}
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
//	@Summary      渠道分类启停
//	@Description  停用 = 从模型配置菜单、批量添加校验与站点推送规则中撤下；行与名单留库
//	@Tags         nasub-channel-types
//	@Accept       json
//	@Param        id    path  int                          true  "分类 id"
//	@Param        body  body  dto.ChannelTypeStatusReq     true  "{ \"enabled\": bool }"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channel-types/{id}/status [post]
func (e ChannelTypes) Status(c *gin.Context) {
	s := service.ChannelTypes{}
	req := dto.ChannelTypeStatusReq{}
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
