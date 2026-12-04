package apis

import (
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/worker"
)

type ProxyPool struct {
	api.Api
}

// List
//
//	@Summary      代理池清单
//	@Description  服务端分页 + 备注/地址模糊 + 心跳状态过滤（alive/dead/unknown）；状态由后台心跳维护
//	@Tags         nasub-proxy-pool
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/proxy-pool [get]
func (e ProxyPool) List(c *gin.Context) {
	s := service.ProxyPool{}
	req := dto.ProxyPoolGetPageReq{}
	list := make([]dto.ProxyPoolView, 0)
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
//	@Summary      批量入库代理
//	@Description  逐条校验（http/https/socks5/socks5h）并按 host:port 去重，重复/非法行跳过并回原因；成功后唤醒心跳立即探测
//	@Tags         nasub-proxy-pool
//	@Accept       json
//	@Param        body  body  dto.ProxyPoolAddReq  true  "items: [{label, url}]"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/proxy-pool [post]
func (e ProxyPool) Create(c *gin.Context) {
	s := service.ProxyPool{}
	req := dto.ProxyPoolAddReq{}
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
	res, err := s.Create(c.Request.Context(), req, user.GetUserId(c), user.GetUserName(c))
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	// 入库即唤醒心跳（非阻塞）：写者副本几秒内给出首轮状态；本副本不是
	// 写者时 kick 落空，等下一个心跳周期。
	worker.KickProxyProbe()
	e.OK(res, "ok")
}

// Remove
//
//	@Summary      删除代理
//	@Description  硬删一条代理（审计留档）；引用它的池内渠道立即迁到可用替补（与心跳判死同一机制），响应回迁移条数；心跳下一轮不再探测
//	@Tags         nasub-proxy-pool
//	@Param        id  path  int  true  "代理 id"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/proxy-pool/{id} [delete]
func (e ProxyPool) Remove(c *gin.Context) {
	s := service.ProxyPool{}
	req := dto.ProxyPoolIdReq{}
	if err := e.MakeContext(c).MakeOrm().Bind(&req, nil).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	res, err := s.Remove(c.Request.Context(), req, user.GetUserId(c), user.GetUserName(c))
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(res, "ok")
}
