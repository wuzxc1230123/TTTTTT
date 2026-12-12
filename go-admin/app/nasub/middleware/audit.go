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
	// key = "METHOD " + gin 路由模板（c.FullPath()）。播报与模型配置的写
	// 操作都无服务层埋点，全部走中间件兜底；这里只给动作起更精确的名，
	// covered 保持 false——成功与失败都由中间件记账。
	"POST /api/v1/nasub/model-configs":        {action: "modelconfig.add", target: "modelconfig"},
	"POST /api/v1/nasub/model-configs/status": {action: "modelconfig.status", target: "modelconfig"},
	// sites（后台）：站点的写与测试（test 会触发对站点的真实联网）都走
	// 中间件兜底记账——探测失败被拒的写同样留痕。
	"POST /api/v1/nasub/sites":            {action: "site.create", target: "site"},
	"PUT /api/v1/nasub/sites/:id":         {action: "site.update", target: "site", idParam: "id"},
	"POST /api/v1/nasub/sites/:id/status": {action: "site.status", target: "site", idParam: "id"},
	"POST /api/v1/nasub/sites/:id/test":   {action: "site.test", target: "site", idParam: "id"},
	// 推送规则（后台）：保存与启停都记账（目标记到规则行所属的站点）。
	"PUT /api/v1/nasub/sites/:id/push-rules":              {action: "site.rule_save", target: "site_rule", idParam: "id"},
	"POST /api/v1/nasub/sites/:id/push-rules/:rid/status": {action: "site.rule_status", target: "site_rule", idParam: "rid"},
	// 子账号（后台）：写路径都记账——账号凭据在 body 里，中间件不读。
	"POST /api/v1/nasub/sub-suppliers":            {action: "subsupplier.create", target: "sub_supplier"},
	"PUT /api/v1/nasub/sub-suppliers/:id":         {action: "subsupplier.update", target: "sub_supplier", idParam: "id"},
	"POST /api/v1/nasub/sub-suppliers/:id/status": {action: "subsupplier.status", target: "sub_supplier", idParam: "id"},
	// 子账号（工作台）：供应商自己养名下子供应商——同口径的三个写路径，
	// 与后台那组分流只差路由前缀，审计动作名共用（actor 区分了两边）。
	"POST /api/v1/nasub/portal/sub-suppliers":            {action: "subsupplier.create", target: "sub_supplier"},
	"PUT /api/v1/nasub/portal/sub-suppliers/:id":         {action: "subsupplier.update", target: "sub_supplier", idParam: "id"},
	"POST /api/v1/nasub/portal/sub-suppliers/:id/status": {action: "subsupplier.status", target: "sub_supplier", idParam: "id"},
	// 供应商（后台）：创建与启停记账（同子供应商口径——账号凭据在 body 里）。
	"POST /api/v1/nasub/suppliers":            {action: "supplier.create", target: "supplier"},
	"POST /api/v1/nasub/suppliers/:id/status": {action: "supplier.status", target: "supplier", idParam: "id"},
	// 折扣分组（后台）：组的写与明细整批替换都记账。
	"POST /api/v1/nasub/discount-groups":            {action: "discountgroup.create", target: "discount_group"},
	"PUT /api/v1/nasub/discount-groups/:id":         {action: "discountgroup.update", target: "discount_group", idParam: "id"},
	"POST /api/v1/nasub/discount-groups/:id/status": {action: "discountgroup.status", target: "discount_group", idParam: "id"},
	"PUT /api/v1/nasub/discount-groups/:id/details": {action: "discountgroup.details", target: "discount_group", idParam: "id"},
	// 上传密钥（工作台）：密钥在 body 里，中间件不读——只记谁传了、成功与否。
	"POST /api/v1/nasub/keys": {action: "supplykey.create", target: "supply_key"},
	// 密钥生命周期（工作台）：停用启用/换钥/撤下/重推/测试都记账（body
	// 里的密钥不读）。
	"POST /api/v1/nasub/keys/status":       {action: "supplykey.status", target: "supply_key"},
	"PUT /api/v1/nasub/keys/content":       {action: "supplykey.content", target: "supply_key"},
	"POST /api/v1/nasub/keys/offline":      {action: "supplykey.offline", target: "supply_key"},
	"POST /api/v1/nasub/keys/repush":       {action: "supplykey.repush", target: "supply_key"},
	"POST /api/v1/nasub/keys/channel-test": {action: "supplykey.test", target: "supply_key_channel"},
	// 结算（后台）：落单成功由服务层埋点独占（金额口径与「人工结算金额 −
	// 子表合计」的差额进 Detail，见 Settlements.auditSettle）——covered 路由
	// 的失败仍由中间件补记（「每次拒绝都留痕」的承诺不变）。
	"POST /api/v1/nasub/settlements/settle": {action: "settlement.settle", target: "settlement_order", covered: true},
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
