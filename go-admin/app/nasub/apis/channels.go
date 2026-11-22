package apis

import (
	"errors"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/middleware"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/audit"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/newapi"
)

type Channels struct {
	api.Api
}

// nasubCaller is who is asking, in the shape the channel domain takes: the
// user, their reach (datascope 1) and the supplier judgement (profile
// existence — design doc A2). The profile count is cached on the request:
// SupplierGuard has usually answered it already on the guarded routes.
func nasubCaller(c *gin.Context) channels.Caller {
	id := int64(user.GetUserId(c))
	ds, _ := c.Get("datascope")
	dsStr, _ := ds.(string)
	supplier := false
	if runtime.Orm() != nil {
		supplier, _ = middleware.IsSupplier(c, int(id))
	}
	return channels.Caller{UserID: id, Username: user.GetUserName(c), AllData: dsStr == "1", Supplier: supplier}
}

// clientErr answers a connection.Error with its own status and text, and
// everything else as an internal error that quotes nothing.
func clientErr(e *api.Api, err error, msg string) {
	var ce *connection.Error
	if errors.As(err, &ce) {
		e.Error(ce.Status, err, ce.Msg)
		return
	}
	e.Error(500, err, msg)
}

// fanOutOK answers a change every pool should take: nothing when they all
// did, else the pools the push worker still brings in line (the old 202).
func fanOutOK(e *api.Api, pending []int64) {
	if len(pending) == 0 {
		e.OK(nil, "ok")
		return
	}
	e.OK(gin.H{"pending_pools": pending}, "部分号池尚未生效，稍后由推送服务补齐")
}

// GetChannelsList
//
//	@Summary      渠道列表（分页）
//	@Description  合并视图（快照+缓存行+实时消耗）；供应商只见自己的活动渠道；usage 为整个过滤集的消耗汇总（结算口径）
//	@Tags         nasub-channels
//	@Param        name         query  string  false  "推送名模糊匹配"
//	@Param        pool_id      query  int     false  "投放所在号池"
//	@Param        template_id  query  int     false  "上号所用模板"
//	@Param        status       query  int     false  "1 启用 / 2 停用"
//	@Param        owner        query  string  false  "self：仅管理员自上的号"
//	@Param        owner_name   query  string  false  "归属用户名模糊匹配（管理员）"
//	@Param        user_id      query  int     false  "按供应商过滤（管理员）"
//	@Param        pageIndex    query  int     false  "页码，从 1 起"
//	@Param        pageSize     query  int     false  "每页条数"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router       /api/v1/nasub/channels [get]
func (e Channels) GetChannelsList(c *gin.Context) {
	s := channels.Service{}
	req := dto.ChannelsGetPageReq{}
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).Errors; err != nil {
		e.Errors = err
		return
	}
	if req.UserID < 0 {
		e.Error(400, nil, "无效的 user_id")
		return
	}
	list, count, usage, err := s.List(c.Request.Context(), nasubCaller(c), channels.ListQuery{
		OwnerSelf: req.OwnerSelf == "self", UserID: req.UserID, OwnerName: req.OwnerName,
		Name: req.Name, PoolID: req.PoolID, TemplateID: req.TemplateID, Status: req.Status,
		PageIndex: req.GetPageIndex(), PageSize: req.GetPageSize(),
	})
	if err != nil {
		clientErr(&e.Api, err, "获取渠道列表失败")
		return
	}
	// PageOK 的信封定长 {list,count,pageIndex,pageSize}；消耗汇总挂同级
	// usage 字段（useTable 只读 list/count，面板多读 usage）。
	e.OK(gin.H{"list": list, "count": count, "pageIndex": req.GetPageIndex(),
		"pageSize": req.GetPageSize(), "usage": usage}, "ok")
}

// GetChannel
//
//	@Summary      渠道详情
//	@Tags         nasub-channels
//	@Param        id  path  int  true  "渠道本地 id"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channels/{id} [get]
func (e Channels) GetChannel(c *gin.Context) {
	s := channels.Service{}
	id, err := pathID(c)
	if err != nil {
		e.Error(404, err, "渠道不存在")
		return
	}
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	item, err := s.Get(c.Request.Context(), nasubCaller(c), id)
	if err != nil {
		clientErr(&e.Api, err, "获取渠道失败")
		return
	}
	e.OK(item, "ok")
}

// InsertChannel
//
//	@Summary      提交渠道（上号）
//	@Description  按模板校验后落库进推送队列，worker 按号池限速异步推送到号池；batch 一行一个渠道
//	@Tags         nasub-channels
//	@Accept       json
//	@Param        body  body  channels.CreateRequest  true  "上号表单"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router       /api/v1/nasub/channels [post]
func (e Channels) InsertChannel(c *gin.Context) {
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	req := channels.CreateRequest{}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	cl := nasubCaller(c)
	made, err := channels.Create(c.Request.Context(), runtime.Orm(), runtime.Box(), cl.UserID, cl.AllData && !cl.Supplier, req)
	if err != nil {
		e.Logger.Error("nasub channel create: ", err)
		clientErr(&e.Api, err, "提交渠道失败")
		return
	}
	ids := make([]int, len(made))
	idStrs := make([]string, len(made))
	for i, m := range made {
		ids[i] = m.ID
		idStrs[i] = strconv.Itoa(m.ID)
	}
	// The supplier reads their own audit log: it names no owner or template.
	_ = audit.Write(c.Request.Context(), runtime.Orm(), audit.Record{ActorID: int(cl.UserID), ActorName: cl.Username,
		Action: "channel.create", Target: "channel", TargetID: strings.Join(idStrs, ","), Success: true,
		Detail: audit.Detail{"count": len(made), "type": req.Type, "mode": req.Mode}})
	e.OK(gin.H{"ids": ids}, "提交成功，后台推送中")
}

// TestChannel
//
//	@Summary      测试渠道
//	@Tags         nasub-channels
//	@Param        id       path  int     true  "渠道本地 id"
//	@Param        pool_id  query int     false  "指定号池（默认 lead）"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channels/{id}/test [post]
func (e Channels) TestChannel(c *gin.Context) {
	s := channels.Service{}
	id, poolID, err := idAndPool(c)
	if err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	var opts newapi.TestOptions
	_ = c.ShouldBindJSON(&opts) // the parameters are optional
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	cl := nasubCaller(c)
	ok, msg, secs, err := s.Test(c.Request.Context(), cl, id, poolID, opts, int(cl.UserID), cl.Username)
	if err != nil {
		clientErr(&e.Api, err, "测试渠道失败")
		return
	}
	e.OK(gin.H{"success": ok, "message": msg, "time": secs}, "ok")
}

// SetChannelRate
//
//	@Summary      设置渠道结算折扣（覆盖模板；null 清除回随模板）
//	@Description  定价查找 渠道覆盖 > 模板 > 1；仅管理员；对账单与签字冻结当时折扣
//	@Tags         nasub-channels
//	@Accept       json
//	@Param        id    path  int     true  "渠道本地 id"
//	@Param        body  body  object  true  "{\"rate\": 0.5} 或 {\"rate\": null} 清除"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router       /api/v1/nasub/channels/{id}/settle-rate [put]
func (e Channels) SetChannelRate(c *gin.Context) {
	s := channels.Service{}
	id, err := pathID(c)
	if err != nil {
		e.Error(404, err, "渠道不存在")
		return
	}
	var req struct {
		Rate *float64 `json:"rate"`
	}
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	cl := nasubCaller(c)
	if err := s.SetRate(c.Request.Context(), cl, id, req.Rate, int(cl.UserID), cl.Username); err != nil {
		clientErr(&e.Api, err, "设置渠道折扣失败")
		return
	}
	e.OK(nil, "ok")
}

// SetChannelStatus
//
//	@Summary      启用/禁用渠道
//	@Tags         nasub-channels
//	@Accept       json
//	@Param        id    path  int  true  "渠道本地 id"
//	@Param        body  body  object  true  "{\"status\":1|2}"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channels/{id}/status [post]
func (e Channels) SetChannelStatus(c *gin.Context) {
	s := channels.Service{}
	id, err := pathID(c)
	if err != nil {
		e.Error(404, err, "渠道不存在")
		return
	}
	var req struct {
		Status int `json:"status"`
	}
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	cl := nasubCaller(c)
	pending, err := s.SetStatus(c.Request.Context(), cl, id, req.Status, int(cl.UserID), cl.Username)
	if err != nil {
		clientErr(&e.Api, err, "设置渠道状态失败")
		return
	}
	fanOutOK(&e.Api, pending)
}

// SetChannelKey
//
//	@Summary      修改渠道密钥（远端全部投放 + 本地密封同步替换）
//	@Tags         nasub-channels
//	@Accept       json
//	@Param        id    path  int     true  "渠道本地 id"
//	@Param        body  body  object  true  "{\"key\":\"sk-...\"}"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channels/{id}/key [put]
func (e Channels) SetChannelKey(c *gin.Context) {
	s := channels.Service{}
	id, err := pathID(c)
	if err != nil {
		e.Error(404, err, "渠道不存在")
		return
	}
	var req struct {
		Key string `json:"key"`
	}
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	cl := nasubCaller(c)
	if err := s.SetKey(c.Request.Context(), cl, id, req.Key, int(cl.UserID), cl.Username); err != nil {
		clientErr(&e.Api, err, "修改渠道密钥失败")
		return
	}
	e.OK(nil, "ok")
}

// DeleteChannel
//
//	@Summary      软删渠道（purge=1 时清理本地记录）
//	@Description  软删先在所有号池禁用；purge 仅当号池中已不存在
//	@Tags         nasub-channels
//	@Param        id     path  int     true  "渠道本地 id"
//	@Param        purge  query string  false  "1 清理本地记录"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channels/{id} [delete]
func (e Channels) DeleteChannel(c *gin.Context) {
	s := channels.Service{}
	id, err := pathID(c)
	if err != nil {
		e.Error(404, err, "渠道不存在")
		return
	}
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	cl := nasubCaller(c)
	if c.Query("purge") == "1" {
		if err := s.Purge(c.Request.Context(), cl, id, int(cl.UserID), cl.Username); err != nil {
			clientErr(&e.Api, err, "清理渠道失败")
			return
		}
		e.OK(nil, "ok")
		return
	}
	pending, err := s.SoftDelete(c.Request.Context(), cl, id, int(cl.UserID), cl.Username)
	if err != nil {
		clientErr(&e.Api, err, "删除渠道失败")
		return
	}
	fanOutOK(&e.Api, pending)
}

// RestoreChannel
//
//	@Summary      恢复软删的渠道
//	@Tags         nasub-channels
//	@Param        id  path  int  true  "渠道本地 id"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channels/{id}/restore [post]
func (e Channels) RestoreChannel(c *gin.Context) {
	s := channels.Service{}
	id, err := pathID(c)
	if err != nil {
		e.Error(404, err, "渠道不存在")
		return
	}
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	cl := nasubCaller(c)
	if err := s.Restore(c.Request.Context(), cl, id, int(cl.UserID), cl.Username); err != nil {
		clientErr(&e.Api, err, "恢复渠道失败")
		return
	}
	e.OK(nil, "ok")
}

// RetryPlacement
//
//	@Summary      重试失败的投放
//	@Tags         nasub-channels
//	@Param        id       path  int  true  "渠道本地 id"
//	@Param        pool_id  path  int  true  "号池 id"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channels/{id}/placements/{pool_id}/retry [post]
func (e Channels) RetryPlacement(c *gin.Context) {
	s := channels.Service{}
	id, poolID, err := idAndPool(c)
	if err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	cl := nasubCaller(c)
	if err := s.RetryPlacement(c.Request.Context(), cl, id, int64(poolID), int(cl.UserID), cl.Username); err != nil {
		clientErr(&e.Api, err, "重试投放失败")
		return
	}
	e.OK(nil, "ok")
}

// CancelPlacement
//
//	@Summary      取消未创建的投放
//	@Tags         nasub-channels
//	@Param        id       path  int  true  "渠道本地 id"
//	@Param        pool_id  path  int  true  "号池 id"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channels/{id}/placements/{pool_id} [delete]
func (e Channels) CancelPlacement(c *gin.Context) {
	s := channels.Service{}
	id, poolID, err := idAndPool(c)
	if err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	cl := nasubCaller(c)
	if err := s.CancelPlacement(c.Request.Context(), cl, id, int64(poolID), int(cl.UserID), cl.Username); err != nil {
		clientErr(&e.Api, err, "取消投放失败")
		return
	}
	e.OK(nil, "ok")
}

// ChannelTypes
//
//	@Summary      可用渠道类型（按启用模板）
//	@Tags         nasub-channels
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channel-types [get]
func (e Channels) ChannelTypes(c *gin.Context) {
	s := channels.Service{}
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	out, err := s.Types(c.Request.Context(), nasubCaller(c))
	if err != nil {
		e.Error(500, err, "获取渠道类型失败")
		return
	}
	e.OK(out, "ok")
}

// PoolNames
//
//	@Summary      号池名称列表
//	@Tags         nasub-channels
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/pool-names [get]
func (e Channels) PoolNames(c *gin.Context) {
	s := channels.Service{}
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	e.OK(s.PoolNames(c.Request.Context()), "ok")
}

func pathID(c *gin.Context) (int, error) {
	return strconv.Atoi(c.Param("id"))
}

func idAndPool(c *gin.Context) (id, poolID int, err error) {
	if id, err = pathID(c); err != nil {
		return 0, 0, err
	}
	// 0 或负数不是渠道 id：放下去会退化成"列表第一条"，命中别人的渠道。
	if id <= 0 {
		return 0, 0, errors.New("渠道 id 无效")
	}
	if raw := c.Param("pool_id"); raw != "" {
		if poolID, err = strconv.Atoi(raw); err != nil {
			return 0, 0, err
		}
		return id, poolID, nil
	}
	if raw := c.Query("pool_id"); raw != "" {
		if poolID, err = strconv.Atoi(raw); err != nil {
			return 0, 0, err
		}
	}
	return id, poolID, nil
}
