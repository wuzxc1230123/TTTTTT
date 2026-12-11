package apis

import (
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/dto"
)

// AdminSupplyKeys 后台「密钥管理」（配置与运维目录）：全部供应商的提交
// ——归属人随行的聚合清单、渠道任务明细与请求日志，外加紧急运维（停用/
// 启用、撤下、配置重推、渠道测试）。工作台面（/nasub/keys）只看自己的，
// 这里看全部；可见性边界在路由层（SupplierGuard 挡供应商，admin 专用），
// 写操作经 Audit 留痕。
type AdminSupplyKeys struct {
	api.Api
}

// List
//
//	@Summary      全部密钥清单
//	@Description  后台视角按提交聚合（一行一次提交）：提交人、标签、分类、密钥数与渠道任务推进计数；label 模糊、分类精确、提交人用户名模糊过滤；status 状态过滤（批内任一密钥停用即整批算停用），start/end 时间范围落在批次最后更新时间（主表行与渠道子表行取大）上
//	@Tags         nasub-admin-keys
//	@Param        channelType  query  string  false  "渠道分类精确匹配"
//	@Param        label        query  string  false  "标签模糊匹配"
//	@Param        owner        query  string  false  "提交人用户名模糊匹配"
//	@Param        status       query  int     false  "1 启用 / 2 停用（批内任一停用即整批停用）；空 = 全部"
//	@Param        start        query  int     false  "起始时间（unix 秒，含，批次最后更新）"
//	@Param        end          query  int     false  "截止时间（unix 秒，不含，批次最后更新）"
//	@Param        pageIndex    query  int     false  "页码，从 1 起"
//	@Param        pageSize     query  int     false  "每页条数"
//	@Security     Bearer
//	@Success      200  {object} response.Response{data=response.List{list=[]dto.AdminSupplyKeyItem}}
//	@Router       /api/v1/nasub/admin/keys [get]
func (e AdminSupplyKeys) List(c *gin.Context) {
	s := service.Keys{}
	req := dto.AdminSupplyKeyGetPageReq{}
	list := make([]dto.AdminSupplyKeyItem, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if req.OwnerId <= 0 || !req.IncludeChildren {
		if err := s.AdminList(c.Request.Context(), req, &list, &count); err != nil {
			nasubBizErr(&e.Api, err)
			return
		}
		e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
		return
	}
	base := make([]dto.SupplyKeyItem, 0)
	scopeOwner := req.OwnerId
	if err := s.List(c.Request.Context(), scopeOwner, dto.SupplyKeyGetPageReq{Pagination: req.Pagination, Label: req.Label, ChannelType: req.ChannelType, Family: true, OwnerName: req.Owner}, &base, &count); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	for _, item := range base {
		list = append(list, dto.AdminSupplyKeyItem{SupplyKeyItem: item})
	}
	e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
}

// Channels
//
//	@Summary      一次提交的渠道任务明细（全部归属）
//	@Description  渠道子表行（站点×状态×站点渠道id×推进现状）；state 过滤、channelName/siteName/owner 模糊过滤、status 站点侧现状口径（1 启用 / 2 禁用），空 = 全部
//	@Tags         nasub-admin-keys
//	@Param        submitId    path  string  true  "提交幂等键"
//	@Param        state       query  string  false  "pending / pushing / created / failed / removed；空 = 全部"
//	@Param        channelName query  string  false  "渠道名称模糊匹配"
//	@Param        siteName    query  string  false  "站点名称模糊匹配"
//	@Param        owner       query  string  false  "供应商用户名模糊匹配"
//	@Param        status      query  string  false  "1 启用 / 2 禁用（站点侧现状口径）；空 = 全部"
//	@Param        start       query  int     false  "起始时间（unix 秒，含，渠道行 updated_at）"
//	@Param        end         query  int     false  "截止时间（unix 秒，不含，渠道行 updated_at）"
//	@Param        pageIndex   query  int     false  "页码，从 1 起"
//	@Param        pageSize    query  int     false  "每页条数"
//	@Security     Bearer
//	@Success      200  {object} response.Response{data=response.List{list=[]dto.SupplyKeyChannelItem}}
//	@Router       /api/v1/nasub/admin/keys/{submitId}/channels [get]
func (e AdminSupplyKeys) Channels(c *gin.Context) {
	s := service.Keys{}
	req := dto.SupplyKeyChannelGetReq{}
	list := make([]dto.SupplyKeyChannelItem, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := c.ShouldBindQuery(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := s.AdminKeyChannels(c.Request.Context(), req, &list, &count); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
}

// AllChannels
//
//	@Summary      全部渠道清单（渠道管理）
//	@Description  渠道管理页：跨提交跨站点的所有渠道行，每行带所属提交（submitId/label/ownerName）指回密钥管理页；state/siteId/channelType 精确，label/channelName/siteName/owner 模糊，start/end 时间范围（unix 秒，落在渠道行 updated_at）
//	@Tags         nasub-admin-channels
//	@Param        state        query  string  false  "pending / pushing / created / failed / removed；空 = 全部"
//	@Param        siteId       query  int     false  "站点过滤"
//	@Param        channelType  query  string  false  "渠道分类精确匹配"
//	@Param        label        query  string  false  "提交标签模糊匹配"
//	@Param        channelName  query  string  false  "渠道名称模糊匹配"
//	@Param        siteName     query  string  false  "站点名称模糊匹配"
//	@Param        owner        query  string  false  "供应商用户名模糊匹配"
//	@Param        start        query  int     false  "起始时间（unix 秒，含）"
//	@Param        end          query  int     false  "截止时间（unix 秒，不含）"
//	@Param        pageIndex    query  int     false  "页码，从 1 起"
//	@Param        pageSize     query  int     false  "每页条数"
//	@Security     Bearer
//	@Success      200  {object} response.Response{data=response.List{list=[]dto.AdminSupplyKeyChannelItem}}
//	@Router       /api/v1/nasub/admin/channels [get]
func (e AdminSupplyKeys) AllChannels(c *gin.Context) {
	s := service.Keys{}
	req := dto.AdminSupplyKeyChannelGetReq{}
	list := make([]dto.AdminSupplyKeyChannelItem, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.AdminChannels(c.Request.Context(), req, &list, &count); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
}

// Lost
//
//	@Summary      失联渠道清单
//	@Description  失联渠道页：本地意图与站点现状未收敛的渠道行（推送收敛管道的对账页——一切正常时应为空）。六类来源：push_failed 推送失败终态 / push_retrying 推送重试中 / remote_deleted 站点已删 / delivery_pending 变更未送达 / site_disabled 站点把它关了（手动或自动禁用，快照列区分）/ still_enabled 停用未生效。source 精确（白名单外忽略），供应商/标签/渠道名/站点名模糊，分类精确，start/end 时间范围（unix 秒，落在渠道行 updated_at）
//	@Tags         nasub-admin-lost-channels
//	@Param        source       query  string  false  "失联来源：push_failed / push_retrying / remote_deleted / delivery_pending / site_disabled / still_enabled；空 = 全部"
//	@Param        channelType  query  string  false  "渠道分类精确匹配"
//	@Param        label        query  string  false  "提交标签模糊匹配"
//	@Param        channelName  query  string  false  "渠道名称模糊匹配"
//	@Param        siteName     query  string  false  "站点名称模糊匹配"
//	@Param        owner        query  string  false  "供应商用户名模糊匹配"
//	@Param        start        query  int     false  "起始时间（unix 秒，含）"
//	@Param        end          query  int     false  "截止时间（unix 秒，不含）"
//	@Param        pageIndex    query  int     false  "页码，从 1 起"
//	@Param        pageSize     query  int     false  "每页条数"
//	@Security     Bearer
//	@Success      200  {object} response.Response{data=response.List{list=[]dto.AdminLostChannelItem}}
//	@Router       /api/v1/nasub/admin/lost-channels [get]
func (e AdminSupplyKeys) Lost(c *gin.Context) {
	s := service.Keys{}
	req := dto.AdminLostChannelGetReq{}
	list := make([]dto.AdminLostChannelItem, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.AdminLostChannels(c.Request.Context(), req, &list, &count); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
}

// Anomalies
//
//	@Summary      渠道预警台账清单
//	@Description  渠道预警页：推送/回读/生命周期轮写入的预警台账（一行 = 一个问题实例，指纹去重，复现只涨次数与最近时间；快照列在发现时刻定格）。六档：remote_deleted 站点已删 / auto_disabled 站点自动禁用 / still_enabled 停用未生效 / push_stuck 推送未收口 / delivery_stuck 变更未送达 / site_read_error 站点回读异常；类别 lifecycle/push/site 由 kind 派生随行下发。status 三态 open（缺省活跃）/resolved/all，category/kind 精确，owner/label/channelName 走快照列模糊，start/end 时间范围（unix 秒，落在 last_seen_at）
//	@Tags         nasub-admin-anomalies
//	@Param        status       query  string  false  "open（缺省，活跃）/ resolved（已平息）/ all"
//	@Param        category     query  string  false  "类别：lifecycle / push / site"
//	@Param        kind         query  string  false  "预警档位精确匹配"
//	@Param        owner        query  string  false  "归属人用户名快照模糊匹配"
//	@Param        label        query  string  false  "提交标签快照模糊匹配"
//	@Param        channelName  query  string  false  "推送名快照模糊匹配"
//	@Param        start        query  int     false  "起始时间（unix 秒，含，最近复现）"
//	@Param        end          query  int     false  "截止时间（unix 秒，不含，最近复现）"
//	@Param        pageIndex    query  int     false  "页码，从 1 起"
//	@Param        pageSize     query  int     false  "每页条数"
//	@Security     Bearer
//	@Success      200  {object} response.Response{data=response.List{list=[]dto.AdminKeyAnomalyItem}}
//	@Router       /api/v1/nasub/admin/anomalies [get]
func (e AdminSupplyKeys) Anomalies(c *gin.Context) {
	s := service.Keys{}
	req := dto.AdminKeyAnomalyGetReq{}
	list := make([]dto.AdminKeyAnomalyItem, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.AdminAnomalies(c.Request.Context(), req, &list, &count); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
}

// ChannelStatus
//
//	@Summary      渠道行级停用/启用（渠道管理，同步下发站点）
//	@Description  聚批渠道有同伴密钥走摘钥/接回（渠道与同伴不受牵连），独占渠道走渠道级启停；落意图后当场下发站点（synced=false 时对账轮稍后续推，message 带原因）
//	@Tags         nasub-admin-channels
//	@Accept       json
//	@Param        body  body  dto.SupplyKeyChannelStatusReq  true  "id + enabled"
//	@Security     Bearer
//	@Success      200  {object} response.Response{data=gin.H{synced=bool,message=string}}
//	@Router       /api/v1/nasub/admin/channels/status [post]
func (e AdminSupplyKeys) ChannelStatus(c *gin.Context) {
	s := service.Keys{}
	req := dto.SupplyKeyChannelStatusReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	synced, note, err := s.AdminSetChannelStatus(c.Request.Context(), req.Id, req.Enabled)
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(gin.H{"synced": synced, "message": note}, "ok")
}

// Logs
//
//	@Summary      一次提交的请求日志（全部归属）
//	@Description  同步 worker 抄回的有归属消费日志；modelName 精确、siteId 过滤
//	@Tags         nasub-admin-keys
//	@Param        submitId   path  string  true  "提交幂等键"
//	@Param        modelName  query  string  false  "模型名精确匹配"
//	@Param        siteId     query  int     false  "站点过滤"
//	@Param        pageIndex  query  int     false  "页码，从 1 起"
//	@Param        pageSize   query  int     false  "每页条数"
//	@Security     Bearer
//	@Success      200  {object} response.Response{data=response.List{list=[]dto.SupplyKeyLogItem}}
//	@Router       /api/v1/nasub/admin/keys/{submitId}/logs [get]
func (e AdminSupplyKeys) Logs(c *gin.Context) {
	s := service.Keys{}
	req := dto.SupplyKeyLogGetReq{}
	list := make([]dto.SupplyKeyLogItem, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := c.ShouldBindQuery(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := s.AdminKeyLogs(c.Request.Context(), req, &list, &count); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
}

// AdminLogs
//
//	@Summary      请求日志全局明细（平铺，续页游标）
//	@Description  跨提交跨站点的有归属消费日志：批次（标签/主表行）、提交人、站点、模型、Tokens、额度、耗时随行；时间倒序，next 为下一页游标（null = 没有了），不提供总数；start/end 必填（unix 秒，左闭右开），单次最多 30 天
//	@Tags         nasub-admin-keys
//	@Param        start         query  int     true   "起始时间（unix 秒）"
//	@Param        end           query  int     true   "截止时间（unix 秒，不含）"
//	@Param        label         query  string  false  "批次标签模糊匹配"
//	@Param        channelName   query  string  false  "渠道名称模糊匹配"
//	@Param        siteName      query  string  false  "站点名称模糊匹配"
//	@Param        modelName     query  string  false  "模型名，精确匹配"
//	@Param        cursorAt      query  int     false  "续页游标：上一页最后一行的 created_at"
//	@Param        cursorLogId   query  int     false  "续页游标：上一页最后一行的 log_id"
//	@Param        cursorSiteId  query  int     false  "续页游标：上一页最后一行的 site_id"
//	@Param        limit         query  int     false  "每页行数，默认 20，最多 200"
//	@Security     Bearer
//	@Success      200  {object} response.Response{data=dto.AdminLogPage}
//	@Router       /api/v1/nasub/admin/logs [get]
func (e AdminSupplyKeys) AdminLogs(c *gin.Context) {
	s := service.Keys{}
	req := dto.AdminLogGetReq{}
	out := dto.AdminLogPage{}
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.AdminLogs(c.Request.Context(), req, &out); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// KeyStatus
//
//	@Summary      密钥停用/启用（后台运维）
//	@Description  本地意图落库，对账轮下发站点（聚批渠道逐钥摘出/接回）；全库定位，无可见域过滤
//	@Tags         nasub-admin-keys
//	@Accept       json
//	@Param        body  body  dto.SupplyKeyStatusReq  true  "id + enabled"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/admin/keys/status [post]
func (e AdminSupplyKeys) KeyStatus(c *gin.Context) {
	s := service.Keys{}
	req := dto.SupplyKeyStatusReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	synced, note, err := s.AdminSetStatus(c.Request.Context(), req.Id, req.Enabled)
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(gin.H{"synced": synced, "message": note}, "ok")
}

// TestRow
//
//	@Summary      渠道测试（后台运维）
//	@Description  对一个渠道子行跑 new-api 的渠道测试（真实模型调用；失败是结果不是错误；model 空=站点自选，指定则测指定模型）
//	@Tags         nasub-admin-keys
//	@Accept       json
//	@Param        body  body  dto.SupplyKeyRowTestReq  true  "channelRowId + model(可选)"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/admin/keys/channel-test [post]
func (e AdminSupplyKeys) TestRow(c *gin.Context) {
	s := service.Keys{}
	req := dto.SupplyKeyRowTestReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	ok, msg, secs, err := s.AdminTestRow(c.Request.Context(), req.ChannelRowId, req.Model)
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(gin.H{"ok": ok, "msg": msg, "seconds": secs}, "ok")
}

// TestStart
//
//	@Summary      发起提交级渠道测试（异步，后台运维）
//	@Description  后台挑该提交已建成渠道中冻结模型名单最多的一行，测一次（站点自选模型），立即回任务号骨架；测试在后台跑，结果经 status 轮询（失败是结果不是错误）。全库定位，无可见域过滤
//	@Tags         nasub-admin-keys
//	@Accept       json
//	@Param        body  body  dto.SubmitTestStartReq  true  "submitId"
//	@Security     Bearer
//	@Success      200  {object} response.Response{data=dto.SubmitTestReport}
//	@Router       /api/v1/nasub/admin/keys/channel-test/start [post]
func (e AdminSupplyKeys) TestStart(c *gin.Context) {
	s := service.Keys{}
	req := dto.SubmitTestStartReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	out, err := s.AdminStartSubmitTest(c.Request.Context(), req.SubmitId)
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// TestStatus
//
//	@Summary      轮询提交级渠道测试结果（后台运维）
//	@Description  回一轮测试的当前快照：done 前只有骨架，done=true 出结论（ok + 失败原因）；任务不存在/过期/归属不符同一口径报错
//	@Tags         nasub-admin-keys
//	@Param        submitId  query  string  true  "提交幂等键"
//	@Param        testId    query  string  true  "start 返回的任务号"
//	@Security     Bearer
//	@Success      200  {object} response.Response{data=dto.SubmitTestReport}
//	@Router       /api/v1/nasub/admin/keys/channel-test/status [get]
func (e AdminSupplyKeys) TestStatus(c *gin.Context) {
	s := service.Keys{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	out, err := s.AdminSubmitTestStatus(c.Request.Context(), c.Query("submitId"), c.Query("testId"))
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}
