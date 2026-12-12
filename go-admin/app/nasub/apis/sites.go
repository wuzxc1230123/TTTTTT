package apis

import (
	"fmt"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/dto"
)

// Sites 站点管理（「配置与运维 · 站点管理」页）：登记待对接的 New API
// 站点，后台专用（SupplierGuard 在路由组上）。凭据只写不读——列表/详情
// 只有 credentialSet 布尔；探测与测试的实时联网动作在 Create/Update/Test。
type Sites struct {
	api.Api
}

// List
//
//	@Summary      站点清单（分页）
//	@Description  名称模糊匹配与启用状态过滤；凭据只报已设置与否
//	@Tags         nasub-sites
//	@Param        name       query  string  false  "名称包含"
//	@Param        status     query  string  false  "enabled / disabled；空 = 全部"
//	@Param        pageIndex  query  int     false  "页码，从 1 起"
//	@Param        pageSize   query  int     false  "每页条数"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/sites [get]
func (e Sites) List(c *gin.Context) {
	s := service.Sites{}
	req := dto.SiteGetPageReq{}
	list := make([]dto.SiteView, 0)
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
//	@Summary      新建站点
//	@Description  现场探测凭据，失败拒绝保存；名称与地址全局唯一；账号密码站点的登录会话随保存持久化（Token 复用）
//	@Tags         nasub-sites
//	@Accept       json
//	@Param        body  body  dto.SiteControl  true  "站点表单"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/sites [post]
func (e Sites) Create(c *gin.Context) {
	s := service.Sites{}
	req := dto.SiteControl{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	view, err := s.Create(c.Request.Context(), req, user.GetUserId(c), user.GetUserName(c))
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(view, "ok")
}

// Update
//
//	@Summary      修改站点
//	@Description  凭据留空保持原值；地址变更需同时提交新凭据并现场探测；平台类型可切换——变更需同时提交新凭据并现场探测，地址不变则站点侧缓存/游标/渠道归属全保留
//	@Tags         nasub-sites
//	@Accept       json
//	@Param        id    path  int              true  "站点 id"
//	@Param        body  body  dto.SiteControl  true  "站点表单"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/sites/{id} [put]
func (e Sites) Update(c *gin.Context) {
	s := service.Sites{}
	id := dto.SiteIdReq{}
	req := dto.SiteControl{}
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
	residual, err := s.Update(c.Request.Context(), id.Id, req, user.GetUserId(c), user.GetUserName(c))
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	// 换址回执：删不掉的旧站渠道有静默漏账风险（台账已落 site_retire_
	// residual），回执里点名让运维核对新旧两站。
	if residual > 0 {
		e.OK(nil, fmt.Sprintf("站点已更新，但 %d 条旧站渠道删除失败——旧渠道可能仍带着密钥服务、其用量将无法同步，已落预警台账，请人工核对旧站", residual))
		return
	}
	e.OK(nil, "ok")
}

// Status
//
//	@Summary      站点启停
//	@Description  停用立即退出推送目标清单（推送方按 enabled 取目标）
//	@Tags         nasub-sites
//	@Accept       json
//	@Param        id    path  int  true  "站点 id"
//	@Param        body  body  object  true  "{ \"enabled\": bool }"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/sites/{id}/status [post]
func (e Sites) Status(c *gin.Context) {
	s := service.Sites{}
	req := dto.SiteStatusReq{}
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
	if err := s.SetStatus(c.Request.Context(), req.Id, req.Enabled, user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}

// LogBackfill
//
//	@Summary      站点日志回补
//	@Description  把同步欠账水位手工压回 from：同步窗口之外的迟到行（站点时钟回拨/备份恢复/补录）借追账机制捞回；仅在无欠账且 from 早于当前游标时受理
//	@Tags         nasub-sites
//	@Accept       json
//	@Param        id    path  int  true  "站点 id"
//	@Param        body  body  dto.SiteLogBackfillReq  true  "{ \"from\": unix秒 }"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/sites/{id}/log-backfill [post]
func (e Sites) LogBackfill(c *gin.Context) {
	s := service.Sites{}
	req := dto.SiteLogBackfillReq{}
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
	backlog, err := s.BackfillLogs(c.Request.Context(), req.Id, req.From)
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(map[string]interface{}{"backlogFrom": backlog}, "ok")
}

// Test
//
//	@Summary      站点全接口探测（异步启动）
//	@Description  立即启动一轮按降级组的全接口探测（读接口七组 + 推送写链路的建删回环），返回任务号与全 pending 骨架报告——探测在后台跑，前端经 GET /test/status 轮询渐进取结果。同站点在途任务直接复用任务号。账号密码站点的会话随探测落库复用
//	@Tags         nasub-sites
//	@Param        id  path  int  true  "站点 id"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/sites/{id}/test [post]
func (e Sites) Test(c *gin.Context) {
	s := service.Sites{}
	id := dto.SiteIdReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&id); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	probeId, report, err := s.StartProbe(c.Request.Context(), id.Id)
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(gin.H{"probeId": probeId, "list": report.Rows, "groups": report.Groups}, "ok")
}

// TestStatus
//
//	@Summary      站点探测任务轮询
//	@Description  取一轮异步探测的当前快照：rows 渐进填充（pending 行未轮到），done 标记整轮结束（groups 只在结束时给裁决）
//	@Tags         nasub-sites
//	@Param        id       path  int    true  "站点 id"
//	@Param        probeId  query string  true  "探测任务号"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/sites/{id}/test/status [get]
func (e Sites) TestStatus(c *gin.Context) {
	s := service.Sites{}
	id := dto.SiteIdReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&id); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	report, done, err := s.ProbeStatus(c.Request.Context(), id.Id, c.Query("probeId"))
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(gin.H{"done": done, "list": report.Rows, "groups": report.Groups}, "ok")
}

// ListRules
//
//	@Summary      站点推送规则清单
//	@Description  每渠道分类一行；行数为 0 时补建默认规则（覆盖存量站点）
//	@Tags         nasub-sites
//	@Param        id  path  int  true  "站点 id"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/sites/{id}/push-rules [get]
func (e Sites) ListRules(c *gin.Context) {
	s := service.Sites{}
	id := dto.SiteIdReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&id); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	rules, err := s.ListRules(c.Request.Context(), id.Id)
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(gin.H{"list": rules}, "ok")
}

// AddRule
//
//	@Summary      添加一条推送规则
//	@Description  channelType 须在启用目录内且该站点尚未添加过同分类（重复拒绝）；启用状态出厂为关闭
//	@Tags         nasub-sites
//	@Accept       json
//	@Param        id    path  int                       true  "站点 id"
//	@Param        body  body  dto.SitePushRuleAddReq    true  "channelType + 分组/分流/折扣"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/sites/{id}/push-rules [post]
func (e Sites) AddRule(c *gin.Context) {
	s := service.Sites{}
	req := dto.SitePushRuleAddReq{}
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
	if err := s.AddRule(c.Request.Context(), req.Id, req); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}

// UpdateRule
//
//	@Summary      修改一条推送规则
//	@Description  分组/分流/折扣/黑名单/模型折扣；分类落库即定，不在表单里
//	@Tags         nasub-sites
//	@Accept       json
//	@Param        id    path  int                        true  "站点 id"
//	@Param        rid   path  int                        true  "规则 id"
//	@Param        body  body  dto.SitePushRuleUpdateReq  true  "规则字段"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/sites/{id}/push-rules/{rid} [put]
func (e Sites) UpdateRule(c *gin.Context) {
	s := service.Sites{}
	req := dto.SitePushRuleUpdateReq{}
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
	if err := s.UpdateRule(c.Request.Context(), req.Id, req.Rid, req); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}

// SiteModels
//
//	@Summary      站点可用模型清单
//	@Description  经站点凭据实时拉取站点登录账号可用的模型名（模型明细的取数来源）
//	@Tags         nasub-sites
//	@Param        id    path  int  true  "站点 id"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/sites/{id}/models [get]
func (e Sites) SiteModels(c *gin.Context) {
	s := service.Sites{}
	id := dto.SiteIdReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&id); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	view, err := s.SiteModels(c.Request.Context(), id.Id, c.Query("channelType"))
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(view, "ok")
}

// RuleStatus
//
//	@Summary      推送规则启停
//	@Description  按 channelType 定位；行不存在则按默认规则物化。启用 = 同意该渠道分类向此站点推送；立即生效
//	@Tags         nasub-sites
//	@Accept       json
//	@Param        id    path  int  true  "站点 id"
//	@Param        body  body  object  true  "{ \"channelType\": \"anthropic\", \"enabled\": bool }"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/sites/{id}/push-rules/status [post]
func (e Sites) RuleStatus(c *gin.Context) {
	s := service.Sites{}
	req := dto.SitePushRuleTypeStatusReq{}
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
	if err := s.SetRuleStatus(c.Request.Context(), req.Id, req.ChannelType, req.Enabled); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}

// Groups
//
//	@Summary      站点上游分组
//	@Description  真实分组接口的缓存（refresh=1 强制现场拉取并回存）
//	@Tags         nasub-sites
//	@Param        id       path  int  true  "站点 id"
//	@Param        refresh  query  bool  false  "强制刷新"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/sites/{id}/groups [get]
func (e Sites) Groups(c *gin.Context) {
	s := service.Sites{}
	id := dto.SiteIdReq{}
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindUri(&id); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	view, err := s.Groups(c.Request.Context(), id.Id, c.Query("refresh") == "1")
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(view, "ok")
}
