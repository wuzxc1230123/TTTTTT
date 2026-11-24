package apis

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"

	"github.com/go-admin-team/go-admin-core/v2/sdk/api"
	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/dto"
)

type Pools struct {
	api.Api
}

// clientErr answers a connection.Error with its own status and text, and
// everything else as an internal error that quotes nothing.
func (e Pools) clientErr(c *gin.Context, err error, msg string) {
	var ce *connection.Error
	if errors.As(err, &ce) {
		e.Error(ce.Status, err, ce.Msg)
		return
	}
	if errors.Is(err, connection.ErrConflict) {
		e.Error(http.StatusConflict, err, "名称或地址已被使用")
		return
	}
	e.Error(500, err, msg)
}

// GetPage
//
//	@Summary      站点列表
//	@Description  凭据只显示是否已设置与 key 库 host；运行状态来自当前连接集
//	@Tags         nasub-pools
//	@Param        name  query  string  false  "名称包含"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/pools [get]
func (e Pools) GetPage(c *gin.Context) {
	s := service.Pools{}
	req := dto.PoolsGetPageReq{}
	list := make([]dto.PoolView, 0)
	var count int64
	err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors
	if err != nil {
		e.Errors = err
		return
	}
	if err := s.GetPage(&req, &list, &count); err != nil {
		e.Error(500, err, "获取站点列表失败")
		return
	}
	e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
}

// Get
//
//	@Summary      站点详情
//	@Tags         nasub-pools
//	@Param        id  path  int  true  "站点 id"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/pools/{id} [get]
func (e Pools) Get(c *gin.Context) {
	s := service.Pools{}
	req := dto.PoolsGetReq{}
	var out dto.PoolView
	err := e.MakeContext(c).MakeOrm().Bind(&req, nil).MakeService(&s.Service).Errors
	if err != nil {
		e.Errors = err
		return
	}
	if err := s.Get(req.Id, &out); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// Groups
//
//	@Summary      站点远端分组列表
//	@Description  读所选站点的 new-api 分组（模板表单的分组下拉数据源）
//	@Tags         nasub-pools
//	@Param        id  path  int  true  "站点 id"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/pools/{id}/groups [get]
func (e Pools) Groups(c *gin.Context) {
	s := service.Pools{}
	req := dto.PoolsGetReq{}
	err := e.MakeContext(c).MakeOrm().Bind(&req, nil).MakeService(&s.Service).Errors
	if err != nil {
		e.Errors = err
		return
	}
	groups, err := s.Groups(c.Request.Context(), req.Id)
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(groups, "ok")
}

// Insert
//
//	@Summary      新建站点
//	@Description  凭据落库后热重载；名称与地址全局唯一
//	@Tags         nasub-pools
//	@Accept       json
//	@Param        body  body  dto.PoolsInsertReq  true  "站点表单"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/pools [post]
func (e Pools) Insert(c *gin.Context) {
	s := service.Pools{}
	req := dto.PoolsInsertReq{}
	err := e.MakeContext(c).MakeOrm().Bind(&req).MakeService(&s.Service).Errors
	if err != nil {
		e.Errors = err
		return
	}
	id, fields, err := s.Insert(c.Request.Context(), &req, user.GetUserId(c), user.GetUserName(c))
	if err != nil {
		e.clientErr(c, err, "新建站点失败")
		return
	}
	e.OK(gin.H{"id": id, "fields": fields}, "新建站点成功")
}

// Update
//
//	@Summary      修改站点
//	@Description  改地址必须带新 PAT 并确认；乐观锁冲突返回 409
//	@Tags         nasub-pools
//	@Accept       json
//	@Param        id    path  int                 true  "站点 id"
//	@Param        body  body  dto.PoolsUpdateReq  true  "站点表单"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/pools/{id} [put]
func (e Pools) Update(c *gin.Context) {
	s := service.Pools{}
	req := dto.PoolsUpdateReq{}
	err := e.MakeContext(c).MakeOrm().Bind(&req).MakeService(&s.Service).Errors
	if err != nil {
		e.Errors = err
		return
	}
	fields, err := s.Update(c.Request.Context(), &req, user.GetUserId(c), user.GetUserName(c))
	if err != nil {
		e.clientErr(c, err, "修改站点失败")
		return
	}
	e.OK(gin.H{"fields": fields}, "修改站点成功")
}


// Test
//
//	@Summary      测试站点连接
//	@Description  只试不存：管理接口 / 状态接口 / 日志导出权限 / 重复检测 分步返回
//	@Tags         nasub-pools
//	@Accept       json
//	@Param        body  body  dto.PoolsTestReq  true  "站点表单（id 0 = 按新站点试）"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/pools/test [post]
func (e Pools) Test(c *gin.Context) {
	s := service.Pools{}
	req := dto.PoolsTestReq{}
	err := e.MakeContext(c).MakeOrm().Bind(&req).MakeService(&s.Service).Errors
	if err != nil {
		e.Errors = err
		return
	}
	steps, ok, err := s.Test(c.Request.Context(), &req)
	if err != nil {
		e.clientErr(c, err, "测试连接失败")
		return
	}
	e.OK(gin.H{"ok": ok, "steps": steps}, "ok")
}

// Dialects 站点类型清单（注册表下发，表单下拉数据源）。
//
//	@Summary      站点类型清单
//	@Description  返回支持的站点方言及能力说明；前端下拉由此动态生成
//	@Tags         nasub-pools
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/pool-dialects [get]
func (e Pools) Dialects(c *gin.Context) {
	// Ping 式：不因取库失败而 500（该元数据不读库，注册表是纯内存数据）。
	e.MakeContext(c).MakeOrm()
	e.OK(connection.Dialects(), "ok")
}
