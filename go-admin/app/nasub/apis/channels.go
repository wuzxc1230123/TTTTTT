package apis

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/middleware"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service"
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
// 供应商调用者再补两笔小查询取层级与家族——总代的渠道视野覆盖名下子供应商。
func nasubCaller(c *gin.Context) channels.Caller {
	id := int64(user.GetUserId(c))
	supplier := false
	if runtime.Orm() != nil {
		supplier, _ = middleware.IsSupplier(c, int(id))
	}
	cl := channels.Caller{UserID: id, Username: user.GetUserName(c), AllData: dataScopeOf(c) == "1", Supplier: supplier}
	if supplier && runtime.Orm() != nil {
		ctx := c.Request.Context()
		cl.Level = service.ProfileLevel(ctx, runtime.Orm(), id)
		cl.FamilyUserIDs = service.FamilyOf(ctx, runtime.Orm(), id)
	}
	return cl
}

// dataScopeOf answers the caller's reach as the token carries it
// (sys_role.data_scope, 1 = 全部数据). It lives in the JWT payload: the gin
// context holds no "datascope" key of its own — nothing here or in the core
// sets one — so a context read came back empty on every request and a
// full-data admin was scoped down to their own rows. A token without the
// claim reads as the narrowest scope; a role whose scope changed keeps the
// old one until its holders sign in again, as the core's own permission
// middleware does.
func dataScopeOf(c *gin.Context) string {
	ds, _ := user.ExtractClaims(c)[jwt.DataScopeKey].(string)
	return ds
}

// clientErr answers a connection.Error with its own status and text, and
// everything else as an internal error that quotes nothing.
func clientErr(e *api.Api, err error, msg string) {
	var ce *connection.Error
	if errors.As(err, &ce) {
		setErrCodeHeader(e, ce.Msg)
		e.Error(ce.Status, err, ce.Msg)
		return
	}
	setErrCodeHeader(e, msg)
	e.Error(500, err, msg)
}

// fanOutOK answers a change every pool should take: nothing when they all
// did, else the pools the push worker still brings in line (the old 202).
func fanOutOK(e *api.Api, pending []int64) {
	if len(pending) == 0 {
		e.OK(nil, "ok")
		return
	}
	e.OK(gin.H{"pending_pools": pending}, "部分站点尚未生效，稍后由推送服务补齐")
}

// GetChannelsList
//
//	@Summary      渠道列表（分页）
//	@Description  合并视图（快照+缓存行+实时消耗）；供应商只见自己的活动渠道；usage 为整个过滤集的消耗汇总（结算口径）
//	@Tags         nasub-channels
//	@Param        name         query  string  false  "关键字模糊匹配：渠道名（标识-日期-时间-随机码）或批次名称（主表）"
//	@Param        pool_id      query  int     false  "投放所在站点"
//	@Param        template_id  query  int     false  "上号所用模板"
//	@Param        type         query  int     false  "渠道类型（经模板过滤）"
//	@Param        status       query  int     false  "1 启用 / 2 停用"
//	@Param        owner        query  string  false  "self：仅管理员自上的号"
//	@Param        owner_name   query  string  false  "归属用户名模糊匹配（管理员）"
//	@Param        user_id      query  int     false  "按供应商过滤（管理员任意，总代含名下家族；供应商限本人或总代名下家族）"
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
	list, count, usage, supplies, err := s.List(c.Request.Context(), nasubCaller(c), channels.ListQuery{
		OwnerSelf: req.OwnerSelf == "self", UserID: req.UserID, OwnerName: req.OwnerName,
		Name: req.Name, PoolID: req.PoolID, TemplateID: req.TemplateID, Type: req.Type, Status: req.Status,
		SupplyID:  int(req.SupplyID),
		PageIndex: req.GetPageIndex(), PageSize: req.GetPageSize(),
	})
	if err != nil {
		clientErr(&e.Api, err, "获取渠道列表失败")
		return
	}
	// PageOK 的信封定长 {list,count,pageIndex,pageSize}；消耗汇总与上传
	// 主表（批次）的子表汇总挂同级 usage/supplies 字段（useTable 只读
	// list/count，面板多读 usage/supplies）。
	e.OK(gin.H{"list": list, "count": count, "pageIndex": req.GetPageIndex(),
		"pageSize": req.GetPageSize(), "usage": usage, "supplies": supplies}, "ok")
}

// InsertChannel
//
//	@Summary      提交渠道（上号）
//	@Description  匹配上号（template_id 须为 0，传非 0 即 400——单模板上号已下线）：按模型交集匹配所选渠道分组的启用模板，每命中一条渠道，请求内同步推送到站点并落库（密钥不落库，随请求飞行）；配置存主表 nasub_supply，渠道挂 supply_id，matches 逐命中回执；标识必填，批次名称与渠道名均按「标识-日期-时间-随机码」生成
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
	made, err := channels.Create(c.Request.Context(), runtime.Orm(), cl.UserID, cl.AllData && !cl.Supplier, req)
	if err != nil {
		e.Logger.Error("nasub channel create: ", err)
		clientErr(&e.Api, err, "提交渠道失败")
		return
	}
	ids := make([]int, len(made.Channels))
	idStrs := make([]string, len(made.Channels))
	for i, m := range made.Channels {
		ids[i] = m.ID
		idStrs[i] = strconv.Itoa(m.ID)
	}
	// The supplier reads their own audit log: it names no owner or template.
	// 幂等回放不是一次新建：count 记 0（本次建出的渠道数），原批次条数另记。
	created := len(made.Channels)
	if made.Replayed {
		created = 0
	}
	detail := audit.Detail{"count": created, "type": req.Type, "mode": req.Mode}
	matched, failed := 0, 0
	for _, m := range made.Matches { // 主表行与逐命中结果进审计
		if m.OK {
			matched++
		} else {
			failed++
		}
	}
	detail["supply_id"], detail["matched"], detail["failed"] = made.SupplyID, matched, failed
	if made.Replayed {
		detail["replayed"], detail["returned"] = true, len(made.Channels)
	}
	_ = audit.Write(c.Request.Context(), runtime.Orm(), audit.Record{ActorID: int(cl.UserID), ActorName: cl.Username,
		Action: "channel.create", Target: "channel", TargetID: auditTargetID(idStrs), Success: true,
		Detail: detail})
	// 推送在请求内同步完成（方案 B），没有「后台推送中」这回事；replayed 让
	// 前端把重复提交如实报出来，而不是「已提交 0 个渠道」。
	e.OK(gin.H{"ids": ids, "label": made.Label, "supply_id": made.SupplyID, "matches": made.Matches,
		"replayed": made.Replayed}, "提交成功")
}

// auditTargetID fits a batch's channel ids into the audit target_id column
// (64 chars): all of them when they fit, else the leading ones with 「+N」
// for the rest — the full count is in the record's detail. Ids start at 10000,
// so eleven of them already overflow the column, and the overflow used to
// cost the whole audit row (the insert failed and nobody looked).
func auditTargetID(ids []string) string {
	const width = 64
	all := strings.Join(ids, ",")
	if len(all) <= width {
		return all
	}
	for n := len(ids) - 1; n > 0; n-- {
		if head := strings.Join(ids[:n], ",") + fmt.Sprintf("+%d", len(ids)-n); len(head) <= width {
			return head
		}
	}
	return fmt.Sprintf("+%d", len(ids))
}

// SetSupplyStatus
//
//	@Summary      批次启停（主表状态级联子表）
//	@Description  意图先行：主表 status 与全部子表渠道 want_status/投放脏标志同事务落库，推送由 worker 收敛（失联渠道页对账）
//	@Tags         nasub-channels
//	@Accept       json
//	@Param        id    path  int  true  "批次（上传主表）id"
//	@Param        body  body  object  true  "{\"status\":1}"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/supplies/{id}/status [post]
func (e Channels) SetSupplyStatus(c *gin.Context) {
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	id, err := pathID(c)
	if err != nil || id <= 0 {
		e.Error(400, nil, "无效的批次 id")
		return
	}
	var req struct {
		Status int `json:"status"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	cl := nasubCaller(c)
	n, err := channels.Service{}.SetSupplyStatus(c.Request.Context(), cl, id, req.Status, int(cl.UserID), cl.Username)
	if err != nil {
		clientErr(&e.Api, err, "批次启停失败")
		return
	}
	e.OK(gin.H{"channels": n}, "批次状态已下发，渠道由推送服务收敛")
}

// LostSync
//
//	@Summary      失联渠道（批次意图与子表/远端状态未收敛）
//	@Description  批次 status ≠ 渠道 want、远端快照 ≠ want、或存在未送达（脏标志）/在途/失败的投放——推送收敛的对账页
//	@Tags         nasub-channels
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channels/lost-sync [get]
func (e Channels) LostSync(c *gin.Context) {
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	list, truncated, err := channels.Service{}.LostChannels(c.Request.Context(), nasubCaller(c), 200)
	if err != nil {
		clientErr(&e.Api, err, "获取失联渠道失败")
		return
	}
	e.OK(gin.H{"list": list, "count": len(list), "truncated": truncated}, "ok")
}

// TestChannel
//
//	@Summary      测试渠道
//	@Tags         nasub-channels
//	@Param        id       path  int     true  "渠道本地 id"
//	@Param        pool_id  query int     false  "指定站点（默认 lead）"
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

// TestChannelDirect
//
//	@Summary      直接测官方（经代理，验证密钥本身）
//	@Description  不经 New API 的测试端点：本服务按渠道类型构造对上游官方的原始请求，经渠道出口代理、用站点上的原始密钥逐一验证（密钥现读现用，不落存储）；没有可用代理时不发送，结果显示「暂时无法检测」
//	@Tags         nasub-channels
//	@Param        id    path  int     true  "渠道本地 id"
//	@Param        body  body  object  true  "{\"model\":\"\",\"content\":\"\"}（model 留空取清单第一个；content 留空随机友好语）"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channels/{id}/test-direct [post]
func (e Channels) TestChannelDirect(c *gin.Context) {
	id, err := pathID(c)
	if err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	var req struct {
		Model   string `json:"model"`
		Content string `json:"content"`
	}
	_ = c.ShouldBindJSON(&req) // 参数可选
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	cl := nasubCaller(c)
	s := channels.Service{}
	results, err := s.TestDirect(c.Request.Context(), cl, id, req.Model, req.Content, int(cl.UserID), cl.Username)
	if err != nil {
		e.Logger.Error("nasub channel test-direct: ", err)
		clientErr(&e.Api, err, "直接测官方失败")
		return
	}
	e.OK(gin.H{"results": results}, "ok")
}

// AdoptRemote
//
//	@Summary      采纳站点现状（失联渠道页「以站点为准」）
//	@Description  渠道 want_status 改为远端快照的实际状态，状态旗与外部归因一并撤下；快照不可读时 409
//	@Tags         nasub-channels
//	@Param        id    path  int  true  "渠道本地 id"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channels/{id}/adopt-remote [post]
func (e Channels) AdoptRemote(c *gin.Context) {
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	id, err := pathID(c)
	if err != nil || id <= 0 {
		e.Error(404, nil, "渠道不存在")
		return
	}
	cl := nasubCaller(c)
	svc := channels.Service{}
	if err := svc.AdoptRemote(c.Request.Context(), cl, id, int(cl.UserID), cl.Username); err != nil {
		clientErr(&e.Api, err, "采纳站点现状失败")
		return
	}
	e.OK(nil, "已采纳站点现状为渠道意图")
}

// ReassertStatus
//
//	@Summary      以本系统为准（失联渠道页）
//	@Description  渠道 want 不动，已建投放重新置脏并立即唤醒，worker 把站点拉回意图
//	@Tags         nasub-channels
//	@Param        id    path  int  true  "渠道本地 id"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channels/{id}/reassert [post]
func (e Channels) ReassertStatus(c *gin.Context) {
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	id, err := pathID(c)
	if err != nil || id <= 0 {
		e.Error(404, nil, "渠道不存在")
		return
	}
	cl := nasubCaller(c)
	svc := channels.Service{}
	if err := svc.ReassertStatus(c.Request.Context(), cl, id, int(cl.UserID), cl.Username); err != nil {
		clientErr(&e.Api, err, "重申渠道意图失败")
		return
	}
	e.OK(nil, "已重申渠道意图，站点由推送服务收敛")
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
//	@Param        body  body  object  true  "{\"key\":\"sk-...\",\"models\":\"gpt-4o,gpt-4o-mini\"}"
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
		Key            string          `json:"key"`
		Models         *string         `json:"models"`
		Extra          json.RawMessage `json:"extra"`
		Proxy          *string         `json:"proxy"`
		RpmLimit       *int            `json:"rpm_limit"`
		RpmRampMinutes *int            `json:"rpm_ramp_minutes"`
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
	pol := channels.RelayPolicy{Proxy: req.Proxy, RpmLimit: req.RpmLimit, RpmRampMinutes: req.RpmRampMinutes}
	pending, err := s.SetKey(c.Request.Context(), cl, id, req.Key, req.Models, req.Extra, pol, int(cl.UserID), cl.Username)
	if err != nil {
		clientErr(&e.Api, err, "修改渠道失败")
		return
	}
	// 未能送达的站点如实上报（旧实现静默 ok，密钥轮换对离线站点未生效时无人知晓）
	fanOutOK(&e.Api, pending)
}

// RetryPlacement
//
//	@Summary      重试失败的投放
//	@Tags         nasub-channels
//	@Param        id       path  int  true  "渠道本地 id"
//	@Param        pool_id  path  int  true  "站点 id"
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
//	@Summary      站点名称列表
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

// Supplies
//
//	@Summary      上传主表（批次）列表（分页）
//	@Description  一次上号提交一行：配置 + 子表渠道汇总（渠道数与已用/已结/待结）；sync_errors 为子渠道同步问题汇总（推送未收敛/上架配置不完整/自动禁用，每渠道一条，封顶 20 条，sync_error_count 为总数）；点标识按 supply_id 取子表渠道明细
//	@Tags         nasub-channels
//	@Param        label      query  string  false  "标识模糊匹配"
//	@Param        type       query  int     false  "渠道分类"
//	@Param        status     query  int     false  "批次意向状态：1 启用 / 2 停用"
//	@Param        user_id    query  int     false  "按供应商过滤（管理员任意，总代含名下家族；供应商限本人或总代名下家族）"
//	@Param        lost       query  bool    false  "只看失联批次：存在主表/子表/远端状态未收敛的渠道（失联渠道页）"
//	@Param        pageIndex  query  int     false  "页码，从 1 起"
//	@Param        pageSize   query  int     false  "每页条数"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/supplies [get]
func (e Channels) Supplies(c *gin.Context) {
	s := channels.Service{}
	req := dto.SuppliesGetPageReq{}
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).Errors; err != nil {
		e.Errors = err
		return
	}
	if req.UserID < 0 {
		e.Error(400, nil, "无效的 user_id")
		return
	}
	list, count, err := s.ListSupplies(c.Request.Context(), nasubCaller(c), channels.SuppliesQuery{
		Label: req.Label, Type: req.Type, Status: req.Status, UserID: req.UserID,
		LostOnly: req.Lost, PageIndex: req.GetPageIndex(), PageSize: req.GetPageSize(),
	})
	if err != nil {
		clientErr(&e.Api, err, "获取上传批次失败")
		return
	}
	e.OK(gin.H{"list": list, "count": count, "pageIndex": req.GetPageIndex(),
		"pageSize": req.GetPageSize()}, "ok")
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

// ResyncStart
//
//	@Summary      触发全量复刻
//	@Description  一次性批量回读全部站点的渠道实况（状态+消耗）进快照列；同一时刻一个任务，worker 的复刻执行器执行
//	@Tags         nasub-channels
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channels/resync [post]
func (e Channels) ResyncStart(c *gin.Context) {
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	cl := nasubCaller(c)
	job, err := channels.Service{}.ResyncStart(c.Request.Context(), cl, int(cl.UserID), cl.Username)
	if err != nil {
		clientErr(&e.Api, err, "触发全量复刻失败")
		return
	}
	e.OK(gin.H{"job": job}, "全量复刻已开始，worker 的复刻执行器按站点×页铺开")
}

// ResyncStatus
//
//	@Summary      全量复刻进度
//	@Description  最近一次全量复刻任务的台账（running/done/failed 与页级进度）
//	@Tags         nasub-channels
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/channels/resync [get]
func (e Channels) ResyncStatus(c *gin.Context) {
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	job, err := channels.Service{}.ResyncStatus(c.Request.Context(), nasubCaller(c))
	if err != nil {
		clientErr(&e.Api, err, "获取全量复刻进度失败")
		return
	}
	e.OK(gin.H{"job": job}, "ok")
}
