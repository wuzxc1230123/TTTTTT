package apis

import (
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/dto"
)

// SupplyKeys 上传密钥（供应商工作台「上传密钥」页）：供应商与子供应商
// 选一个启用的渠道分类提交密钥，命中「启用站点 × 启用规则」的推送面在
// 服务端展开成渠道任务异步推；已受理的提交与渠道任务的推进现状在本页
// 查询（只查自己的，密钥明文永不回显）。分类候选走 /upload-options
// （工作台自己的门——channel-types 是管理面，SupplierGuard 挡供应商）。
type SupplyKeys struct {
	api.Api
}

// Options
//
//	@Summary      上号选项（上传页分类候选）
//	@Description  只有「启用站点 × 启用规则 × 有可推模型 × 有类型码」的分类；groups/models 是命中并集（分组与模型范围的候选源）
//	@Tags         nasub-supply-keys
//	@Security     Bearer
//	@Success      200  {object} response.Response{data=[]dto.SupplyKeyUploadOption}
//	@Router       /api/v1/nasub/upload-options [get]
func (e SupplyKeys) Options(c *gin.Context) {
	s := service.Keys{}
	list := make([]dto.SupplyKeyUploadOption, 0)
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.UploadOptions(c.Request.Context(), &list); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(list, "ok")
}

// Create
//
//	@Summary      上传密钥
//	@Description  校验启用分类与类型码，按启用站点×启用规则展开渠道任务异步推送；标签留空自动生成；requestId 幂等，重复提交按回放答复
//	@Tags         nasub-supply-keys
//	@Accept       json
//	@Param        body  body  dto.SupplyKeyCreateReq  true  "channelType + mode(single/batch) + key + label? + requestId"
//	@Security     Bearer
//	@Success      200  {object} response.Response{data=dto.SupplyKeyCreateResult}
//	@Router       /api/v1/nasub/keys [post]
func (e SupplyKeys) Create(c *gin.Context) {
	s := service.Keys{}
	req := dto.SupplyKeyCreateReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	view, err := s.Create(c.Request.Context(), user.GetUserId(c), req)
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(view, "ok")
}

// List
//
//	@Summary      我的密钥清单
//	@Description  按提交聚合（一行一次提交）：标签/分类/密钥数与渠道任务的推进计数；默认只查自己的提交，family=true 放开到家族（自己+名下子供应商——子供应商管理弹窗用），家族内可按提交人 id 精确/用户名模糊收窄
//	@Tags         nasub-supply-keys
//	@Param        channelType  query  string  false  "渠道分类精确匹配"
//	@Param        label        query  string  false  "标签模糊匹配"
//	@Param        family       query  bool    false  "true = 家族可见集（自己+名下子供应商）；缺省只查自己"
//	@Param        owner        query  int     false  "提交人 user id 精确（家族内收窄）"
//	@Param        ownerName    query  string  false  "提交人用户名模糊（家族内收窄）"
//	@Param        start        query  int     false  "起始时间（unix 秒，含，批次最后更新时间=密钥行与渠道子表行取大）"
//	@Param        end          query  int     false  "截止时间（unix 秒，不含，同上）"
//	@Param        pageIndex    query  int     false  "页码，从 1 起"
//	@Param        pageSize     query  int     false  "每页条数"
//	@Security     Bearer
//	@Success      200  {object} response.Response{data=response.List{list=[]dto.SupplyKeyItem}}
//	@Router       /api/v1/nasub/keys [get]
func (e SupplyKeys) List(c *gin.Context) {
	s := service.Keys{}
	req := dto.SupplyKeyGetPageReq{}
	list := make([]dto.SupplyKeyItem, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.List(c.Request.Context(), user.GetUserId(c), req, &list, &count); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
}

// Channels
//
//	@Summary      一次提交的渠道任务明细
//	@Description  渠道子表行（站点×状态×站点渠道id×推进现状）；提交须属于调用者；state 过滤、channelName/siteName/owner 模糊过滤、status 站点侧现状口径，空 = 全部
//	@Tags         nasub-supply-keys
//	@Param        submitId    path  string  false  "提交幂等键"
//	@Param        state       query  string  false  "pending / pushing / created / failed；空 = 全部"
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
//	@Router       /api/v1/nasub/keys/{submitId}/channels [get]
func (e SupplyKeys) Channels(c *gin.Context) {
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
	if err := s.KeyChannels(c.Request.Context(), user.GetUserId(c), req, &list, &count); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
}

// Logs
//
//	@Summary      一次提交的请求日志
//	@Description  同步 worker 抄回的有归属消费日志（每把密钥经渠道的用量明细）；提交须属于调用者；modelName 精确过滤
//	@Tags         nasub-supply-keys
//	@Param        submitId   path  string  false  "提交幂等键"
//	@Param        modelName  query  string  false  "模型名精确匹配"
//	@Param        pageIndex  query  int     false  "页码，从 1 起"
//	@Param        pageSize   query  int     false  "每页条数"
//	@Security     Bearer
//	@Success      200  {object} response.Response{data=response.List{list=[]dto.SupplyKeyLogItem}}
//	@Router       /api/v1/nasub/keys/{submitId}/logs [get]
func (e SupplyKeys) Logs(c *gin.Context) {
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
	if err := s.KeyLogs(c.Request.Context(), user.GetUserId(c), req, &list, &count); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.PageOK(list, int(count), req.GetPageIndex(), req.GetPageSize(), "ok")
}

// PortalLogs
//
//	@Summary      我的请求日志明细（供应商工作台，平铺，续页游标）
//	@Description  家族可见集内的消费日志（供应商=自己+名下子供应商，子供应商=仅自己，服务端写死）；时间倒序，next 为下一页游标（null = 没有了），不提供总数；start/end 必填（unix 秒，左闭右开），单次最多 30 天
//	@Tags         nasub-supply-keys
//	@Param        start         query  int     true   "起始时间（unix 秒）"
//	@Param        end           query  int     true   "截止时间（unix 秒，不含）"
//	@Param        label         query  string  false  "标签模糊匹配"
//	@Param        channelName   query  string  false  "渠道名称模糊匹配"
//	@Param        siteName      query  string  false  "站点名称模糊匹配"
//	@Param        modelName     query  string  false  "模型名，精确匹配"
//	@Param        cursorAt      query  int     false  "续页游标：上一页最后一行的 created_at"
//	@Param        cursorLogId   query  int     false  "续页游标：上一页最后一行的 log_id"
//	@Param        cursorSiteId  query  int     false  "续页游标：上一页最后一行的 site_id"
//	@Param        limit         query  int     false  "每页行数，默认 20，最多 200"
//	@Security     Bearer
//	@Success      200  {object} response.Response{data=dto.AdminLogPage}
//	@Router       /api/v1/nasub/portal/logs [get]
func (e SupplyKeys) PortalLogs(c *gin.Context) {
	s := service.Keys{}
	req := dto.AdminLogGetReq{}
	out := dto.AdminLogPage{}
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.PortalLogs(c.Request.Context(), user.GetUserId(c), req, &out); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// OwnPortalLogs
//
// @Summary 当前登录用户本人的请求日志
// @Description 仅返回登录用户本人的日志，忽略客户端归属参数，不包含子供应商
// @Tags nasub-supply-keys
// @Param start query int true "起始时间（unix 秒）"
// @Param end query int true "截止时间（unix 秒，不含）"
// @Security Bearer
// @Success 200 {object} response.Response{data=dto.AdminLogPage}
// @Router /api/v1/nasub/portal/logs/mine [get]
func (e SupplyKeys) OwnPortalLogs(c *gin.Context) {
	s := service.Keys{}
	req := dto.AdminLogGetReq{}
	out := dto.AdminLogPage{}
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.OwnPortalLogs(c.Request.Context(), user.GetUserId(c), req, &out); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// Family
//
//	@Summary      我的家族成员（提交人筛选项）
//	@Description  调用者的家族：自己排首位，其后名下子供应商（子供应商的家族只有自己）——「请求日志」页的提交人筛选项由它供给
//	@Tags         nasub-supply-keys
//	@Security     Bearer
//	@Success      200  {object} response.Response{data=[]dto.FamilyMember}
//	@Router       /api/v1/nasub/portal/family [get]
func (e SupplyKeys) Family(c *gin.Context) {
	s := service.Keys{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	family, err := s.Family(c.Request.Context(), user.GetUserId(c))
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(family, "ok")
}

// KeyStatus
//
//	@Summary      密钥停用/启用
//	@Description  本地意图落库，对账轮下发站点 SetStatus；家族内可管理
//	@Tags         nasub-supply-keys
//	@Accept       json
//	@Param        body  body  dto.SupplyKeyStatusReq  true  "id + enabled"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/keys/status [post]
func (e SupplyKeys) KeyStatus(c *gin.Context) {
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
	synced, note, err := s.SetStatus(c.Request.Context(), user.GetUserId(c), req.Id, req.Enabled)
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(gin.H{"synced": synced, "message": note}, "ok")
}

// KeyContent
//
//	@Summary      换钥
//	@Description  本地重封新钥，对账轮下发站点 SetKey（聚批渠道整串重写）
//	@Tags         nasub-supply-keys
//	@Accept       json
//	@Param        body  body  dto.SupplyKeyContentReq  true  "id + key"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/keys/content [put]
func (e SupplyKeys) KeyContent(c *gin.Context) {
	s := service.Keys{}
	req := dto.SupplyKeyContentReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := s.ChangeKey(c.Request.Context(), user.GetUserId(c), req.Id, req.Key); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}

// TestRow
//
//	@Summary      渠道测试
//	@Description  对一个渠道子行跑 new-api 的渠道测试（真实模型调用；失败是结果不是错误；model 空=站点自选，指定则测指定模型）
//	@Tags         nasub-supply-keys
//	@Accept       json
//	@Param        body  body  dto.SupplyKeyRowTestReq  true  "channelRowId + model(可选)"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/keys/channel-test [post]
func (e SupplyKeys) TestRow(c *gin.Context) {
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
	ok, msg, secs, err := s.TestRow(c.Request.Context(), user.GetUserId(c), req.ChannelRowId, req.Model)
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(gin.H{"ok": ok, "msg": msg, "seconds": secs}, "ok")
}

// TestStart
//
//	@Summary      发起提交级渠道测试（异步）
//	@Description  后台挑该提交已建成渠道中冻结模型名单最多的一行，测一次（站点自选模型），立即回任务号骨架；测试在后台跑，结果经 status 轮询（失败是结果不是错误）。家族口径：提交须属 caller 家族
//	@Tags         nasub-supply-keys
//	@Accept       json
//	@Param        body  body  dto.SubmitTestStartReq  true  "submitId"
//	@Security     Bearer
//	@Success      200  {object} response.Response{data=dto.SubmitTestReport}
//	@Router       /api/v1/nasub/keys/channel-test/start [post]
func (e SupplyKeys) TestStart(c *gin.Context) {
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
	out, err := s.PortalStartSubmitTest(c.Request.Context(), user.GetUserId(c), req.SubmitId)
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}

// TestStatus
//
//	@Summary      轮询提交级渠道测试结果
//	@Description  回一轮测试的当前快照：done 前只有骨架，done=true 出结论（ok + 失败原因）；任务不存在/过期/归属不符同一口径报错
//	@Tags         nasub-supply-keys
//	@Param        submitId  query  string  true  "提交幂等键"
//	@Param        testId    query  string  true  "start 返回的任务号"
//	@Security     Bearer
//	@Success      200  {object} response.Response{data=dto.SubmitTestReport}
//	@Router       /api/v1/nasub/keys/channel-test/status [get]
func (e SupplyKeys) TestStatus(c *gin.Context) {
	s := service.Keys{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	out, err := s.PortalSubmitTestStatus(c.Request.Context(), c.Query("submitId"), c.Query("testId"))
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(out, "ok")
}
