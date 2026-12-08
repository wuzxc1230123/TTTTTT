package apis

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/channels"
)

// Disable 停用分组/模板的影响面预览与确认后级联停用（决策点 D1 的 C 方案）。
// 停用本身只挡新上号、不动存量渠道；这两条把「会牵动多少在跑渠道」摆到
// 台面上，并在管理员确认后把仍在跑的渠道级联停用（意图先行，worker 收敛）。
// 不确认 = 维持现状。
type Disable struct {
	api.Api
}

// scopeOf reads the route's :kind ("group" / "template") and :id; ok is
// false once the answer is already on its way (400).
func (e Disable) scopeOf(c *gin.Context) (channels.DisableScope, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		e.Error(400, err, "参数不合法")
		return channels.DisableScope{}, false
	}
	scope, err := channels.DisableScopeOf(c.Param("kind"), id)
	if err != nil {
		e.Error(400, err, "参数不合法")
		return channels.DisableScope{}, false
	}
	return scope, true
}

// Impact
//
//	@Summary      停用影响面预览
//	@Description  分组/模板下仍在跑的渠道数、投放站点数、涉及批次与供应商数，以及其中所在站点会拒绝停用的渠道数（只读，停用前弹窗用）
//	@Tags         nasub-disable
//	@Param        kind  path  string  true  "group 或 template"
//	@Param        id    path  int     true  "分组/模板 id"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/disable-impact/{kind}/{id} [get]
func (e Disable) Impact(c *gin.Context) {
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	scope, ok := e.scopeOf(c)
	if !ok {
		return
	}
	out, err := channels.DisableImpactOf(c.Request.Context(), runtime.Orm(), scope)
	if err != nil {
		clientErr(&e.Api, err, "读取停用影响面失败")
		return
	}
	e.OK(out, "ok")
}

// Cascade
//
//	@Summary      停用后级联停用存量渠道
//	@Description  把分组/模板下仍在跑的渠道全部落成停用意图（与投放脏标志同事务），站点由推送服务收敛；须先看过影响面并确认；审计留痕
//	@Tags         nasub-disable
//	@Param        kind  path  string  true  "group 或 template"
//	@Param        id    path  int     true  "分组/模板 id"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/disable-cascade/{kind}/{id} [post]
func (e Disable) Cascade(c *gin.Context) {
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Errors = err
		return
	}
	scope, ok := e.scopeOf(c)
	if !ok {
		return
	}
	done, err := channels.DisableCascade(c.Request.Context(), runtime.Orm(), scope, user.GetUserId(c), user.GetUserName(c))
	if err != nil {
		clientErr(&e.Api, err, "级联停用失败")
		return
	}
	e.OK(done, "ok")
}
