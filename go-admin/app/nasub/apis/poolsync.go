package apis

import (
	"github.com/gin-gonic/gin"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"

	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/dto"
)

// GetSync
//
//	@Summary      号池同步状态
//	@Tags         nasub-pools
//	@Param        id  path  int  true  "号池 id"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/pools/{id}/sync [get]
func (e Pools) GetSync(c *gin.Context) {
	s := service.Pools{}
	req := dto.SyncControlReq{}
	var out dto.PoolSyncView
	err := e.MakeContext(c).MakeOrm().Bind(&req, nil).MakeService(&s.Service).Errors
	if err != nil {
		e.Errors = err
		return
	}
	if err := s.GetSync(req.Id, &out); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// SetSync
//
//	@Summary      设置号池同步
//	@Description  开关/频率/窗口/轮数；从未跑过的开启时按 backfill_days 回补起点
//	@Tags         nasub-pools
//	@Accept       json
//	@Param        id    path  int                   true  "号池 id"
//	@Param        body  body  dto.SyncControlReq    true  "同步设置"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/pools/{id}/sync [put]
func (e Pools) SetSync(c *gin.Context) {
	s := service.Pools{}
	req := dto.SyncControlReq{}
	err := e.MakeContext(c).MakeOrm().Bind(&req).MakeService(&s.Service).Errors
	if err != nil {
		e.Errors = err
		return
	}
	if err := s.SetSync(c.Request.Context(), &req, user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "同步设置已保存")
}

// ResetSync
//
//	@Summary      清空并重新同步
//	@Description  删该池 Mongo 日志、游标回拨、未处理冲突结案，随后重新回补
//	@Tags         nasub-pools
//	@Accept       json
//	@Param        id    path  int                 true  "号池 id"
//	@Param        body  body  dto.SyncResetReq    true  "回补天数"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/pools/{id}/sync/reset [post]
func (e Pools) ResetSync(c *gin.Context) {
	s := service.Pools{}
	req := dto.SyncResetReq{}
	err := e.MakeContext(c).MakeOrm().Bind(&req).MakeService(&s.Service).Errors
	if err != nil {
		e.Errors = err
		return
	}
	if err := s.ResetSync(c.Request.Context(), &req, user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "已开始重新同步")
}

// ListConflicts
//
//	@Summary      号池同步冲突
//	@Description  未处理在前；处理完最后一条暂停的同步自动恢复
//	@Tags         nasub-pools
//	@Param        id  path  int  true  "号池 id"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/pools/{id}/conflicts [get]
func (e Pools) ListConflicts(c *gin.Context) {
	s := service.Pools{}
	req := dto.SyncResetReq{}
	list := make([]dto.ConflictView, 0)
	err := e.MakeContext(c).MakeOrm().Bind(&req, nil).MakeService(&s.Service).Errors
	if err != nil {
		e.Errors = err
		return
	}
	if err := s.ListConflicts(req.Id, &list); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(list, "ok")
}

// ResolveConflict
//
//	@Summary      处理一条同步冲突
//	@Tags         nasub-pools
//	@Accept       json
//	@Param        id    path  int                      true  "号池 id"
//	@Param        body  body  dto.ConflictResolveReq   true  "冲突 id"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/pools/{id}/conflicts/resolve [post]
func (e Pools) ResolveConflict(c *gin.Context) {
	s := service.Pools{}
	req := dto.ConflictResolveReq{}
	err := e.MakeContext(c).MakeOrm().Bind(&req).MakeService(&s.Service).Errors
	if err != nil {
		e.Errors = err
		return
	}
	resumed, err := s.ResolveConflict(c.Request.Context(), &req, user.GetUserId(c), user.GetUserName(c))
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(gin.H{"resumed": resumed}, "ok")
}
