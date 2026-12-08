package apis

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service/channels"
)

// UpstreamGrants 管理员的上游域名特批名单（方案决策点 D5）：Azure / AWS
// Claude 代理官方域之外，逐 host 特批供应商粘贴的上游地址，事由留痕，授予
// 与撤销都写审计。路由挂 SupplierGuard（供应商进不了后台）+ Audit。
type UpstreamGrants struct {
	api.Api
}

// grantReq 是登记请求的体：host 裸域名（不带协议/端口/路径），note 事由。
type grantReq struct {
	Host string `json:"host" binding:"required"`
	Note string `json:"note"`
}

// List
//
//	@Summary      特批上游域名清单
//	@Description  现行特批（软删的撤销记录在审计里，不在清单）
//	@Tags         nasub-upstream-grants
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/upstream-grants [get]
func (e UpstreamGrants) List(c *gin.Context) {
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	e.OK(channels.ListUpstreamGrants(c.Request.Context(), e.Orm), "ok")
}

// Create
//
//	@Summary      特批上游域名登记
//	@Description  逐 host 精确登记（裸域名，无协议/端口/路径/通配符）；内网与
//	@Description  回环地址拒绝特批。已登记的重复提交更新事由。写审计。
//	@Tags         nasub-upstream-grants
//	@Accept       json
//	@Param        body  body  grantReq  true  "{host, note}"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/upstream-grants [post]
func (e UpstreamGrants) Create(c *gin.Context) {
	req := grantReq{}
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		e.Error(400, err, "参数不合法")
		return
	}
	row, err := channels.GrantUpstreamHost(c.Request.Context(), e.Orm, req.Host, req.Note,
		user.GetUserId(c), user.GetUserName(c))
	if err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(row, "ok")
}

// Remove
//
//	@Summary      撤销特批
//	@Description  软删：名单立即收回该 host，撤销动作在审计里。写审计。
//	@Tags         nasub-upstream-grants
//	@Param        id  path  int  true  "特批记录 id"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/upstream-grants/{id} [delete]
func (e UpstreamGrants) Remove(c *gin.Context) {
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		e.Error(400, err, "参数不合法")
		return
	}
	if err := channels.RevokeUpstreamHost(c.Request.Context(), e.Orm, id,
		user.GetUserId(c), user.GetUserName(c)); err != nil {
		nasubBizErr(&e.Api, err)
		return
	}
	e.OK(nil, "ok")
}
