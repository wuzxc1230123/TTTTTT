package middleware

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"

	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/audit"
)

// Audit 是写操作的兜底审计（AOP 式）：挂在 /nasub 各路由组上，请求走完后
// 自动落一行到 nasub_audit_log——谁（JWT 身份）、做了什么（动作）、对哪条
// 数据（路径参数）、结果如何（业务状态码）。后台与工作台共用同一组路由，
// 中间件在路由层，天然两侧都覆盖。
//
// 与服务层埋点的分工：主写路径已由各 service 调 audit.Write 记录了更富的
// 业务细节（映射表里 covered 标记这些路由）——中间件对它们的成功跳过，避免
// 一次操作两行记录；失败则由中间件补一行（服务层只在成功时落笔，被拒的
// 敏感写不能零留痕）。其余写路由（今天的 pool.test，以及将来新增的任何写
// 接口）无需任何代码即被记录（动作降级为 http.<method>）。新接口的可扩展性
// 就在这里：先自动有行，需要更精确的动作名时在映射表加一条即可。
//
// 只记写操作（POST/PUT/DELETE/PATCH），GET 不进审计表；不读请求体——凭据
// （站点 PAT / 渠道密钥 / 登录密码）都在 body 里，中间件层面就不碰它们。
// 落库走 audit.Write（脱离请求上下文，5s 超时），审计写失败不拖累请求。
type auditRoute struct {
	action  string // 审计动作名；未映射路由降级为 http.<method>
	target  string // 目标类型（channel/pool/…）；空记 route
	idParam string // 从哪个路径参数取目标 id；空不取
	covered bool   // 服务层已埋点：成功时中间件跳过，失败由中间件补记
}

var auditRoutes = map[string]auditRoute{
	// key = "METHOD " + gin 路由模板（c.FullPath()）
	// channels（后台与工作台共用；六条主写路径服务层已记）
	"POST /api/v1/nasub/channels":                                {action: "channel.create", target: "channel", covered: true},
	"POST /api/v1/nasub/channels/:id/test":                       {action: "channel.test", target: "channel", idParam: "id", covered: true},
	"POST /api/v1/nasub/channels/:id/status":                     {action: "channel.status", target: "channel", idParam: "id", covered: true},
	"PUT /api/v1/nasub/channels/:id/key":                         {action: "channel.edit", target: "channel", idParam: "id", covered: true},
	"POST /api/v1/nasub/channels/:id/placements/:pool_id/retry":  {action: "channel.placement_retry", target: "channel", idParam: "id", covered: true},
	// 特殊折扣申请（发起=工作台侧写，审批服务层已记 covered）
	"POST /api/v1/nasub/portal/rate-applies":                     {action: "rate.apply", target: "rate_apply", covered: true},
	"POST /api/v1/nasub/rate-applies/:id/review":                 {action: "rate.review", target: "rate_apply", idParam: "id", covered: true},
	// pools（后台）
	"POST /api/v1/nasub/pools":      {action: "pool.create", target: "pool", covered: true},
	"PUT /api/v1/nasub/pools/:id":   {action: "pool.update", target: "pool", idParam: "id", covered: true},
	"POST /api/v1/nasub/pools/test": {action: "pool.test", target: "pool"},
	// templates（后台）
	"POST /api/v1/nasub/templates":           {action: "template.create", target: "template", covered: true},
	"PUT /api/v1/nasub/templates/:id":        {action: "template.update", target: "template", idParam: "id", covered: true},
	"PUT /api/v1/nasub/templates/:id/status": {action: "template.status", target: "template", idParam: "id", covered: true},
	// users（供应商身份/结算，后台）
	"POST /api/v1/nasub/users":            {action: "user.create_supplier", target: "user", covered: true},
	"POST /api/v1/nasub/users/:id/supplier":   {action: "user.supplier", target: "user", idParam: "id", covered: true},
	"DELETE /api/v1/nasub/users/:id/supplier": {action: "user.unsupplier", target: "user", idParam: "id", covered: true},
	"POST /api/v1/nasub/users/:id/settlements": {action: "settlement.create", target: "settlement", covered: true},
	// 折扣直调（供应商管理页折扣弹窗）：设定/恢复都动计价，服务层已记
	// （rate.grant / rate.revoke，detail 带用户/分组/折扣/作废条数）
	"PUT /api/v1/nasub/users/:id/rates":              {action: "rate.grant", target: "rate_apply", idParam: "id", covered: true},
	"DELETE /api/v1/nasub/users/:id/rates/:groupId":  {action: "rate.revoke", target: "rate_apply", idParam: "id", covered: true},
	// type-models（后台）
	"PUT /api/v1/nasub/type-models/:channel_type": {action: "type_models.save", target: "type_model", idParam: "channel_type", covered: true},
	// proxy-pool（后台）：入库/删除服务层已记（proxy_pool.save/delete）
	"POST /api/v1/nasub/proxy-pool":       {action: "proxy_pool.save", target: "proxy", covered: true},
	"DELETE /api/v1/nasub/proxy-pool/:id": {action: "proxy_pool.delete", target: "proxy", idParam: "id", covered: true},
}

// auditPrefix 是 nasub 路由模板的公共前缀：中间件只看本模块的路由。
const auditPrefix = "/api/v1/nasub/"

// Audit 记录本组路由上的写操作；见上方类型注释。挂在组上即可，不改变
// 既有中间件链的语义（在 c.Next() 之后才动作）。
func Audit() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()

		switch c.Request.Method {
		case http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch:
		default:
			return // 只记写操作
		}
		pattern := c.FullPath()
		if pattern == "" || !strings.HasPrefix(pattern, auditPrefix) {
			return // 未注册路由（404）或不在本模块
		}
		actorID := user.GetUserId(c)
		if actorID == 0 {
			return // 没有身份：JWT/Casbin 链在上游已经答过
		}
		// 业务结果：框架 response.OK/Error 会把业务码放进 "status"
		// （200=成功）；没走过响应助手的按 HTTP 状态兜底。
		success := c.Writer.Status() == http.StatusOK
		if v, ok := c.Get("status"); ok {
			if code, ok := v.(int); ok {
				success = code == http.StatusOK
			}
		}
		spec, mapped := auditRoutes[c.Request.Method+" "+pattern]
		if mapped && spec.covered && success {
			return // 服务层已记更富的一行
		}
		// covered 路由的失败由这里补记：服务层只在成功时落笔，连失败一并跳过
		// 的话，被拒的敏感写（校验不过、远端拒绝、越权 404）就零留痕——「每次
		// 拒绝都留痕」是这个包对审计表的承诺。

		action, target := "http."+strings.ToLower(c.Request.Method), "route"
		if mapped {
			if spec.action != "" {
				action = spec.action
			}
			if spec.target != "" {
				target = spec.target
			}
		}

		orm := runtime.Orm()
		if orm == nil {
			return // 审计存储不可用：放行请求，不因审计失败挡业务
		}
		_ = audit.Write(c.Request.Context(), orm, audit.Record{
			ActorID: int(actorID), ActorName: user.GetUserName(c),
			Action: action, Target: target,
			TargetID: targetID(c, spec.idParam), Success: success,
			Detail: audit.Detail{
				"http_method": c.Request.Method, "http_route": pattern,
				"http_status": c.Writer.Status(),
				"query":       querySnippet(c), "ip": c.ClientIP(),
				"latency_ms": time.Since(start).Milliseconds(),
			},
		})
	}
}

// targetID 取目标 id：映射表声明的路径参数，缺省退化到 ":id"。
func targetID(c *gin.Context, param string) string {
	if param == "" {
		param = "id"
	}
	return c.Param(param)
}

// querySnippet 摘取查询串（截到 512 字节）：写请求的 query 一般只有
// 少量定位参数，整段留痕足够；再长也进不了详情列。
func querySnippet(c *gin.Context) string {
	q := c.Request.URL.RawQuery
	if len(q) > 512 {
		q = q[:512]
	}
	return q
}
