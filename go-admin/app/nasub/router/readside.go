package router

import (
	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/common/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerReadSideRouter)
}

// registerReadSideRouter 读侧（共享）：结账日志/平台看板。scope 由
// data_scope + profile 决定（§4.4）——管理员按 data_scope（全部/名下），
// 供应商为家族流水（本人+名下子供应商）。看板按需求开放给供应商角色：
// 读的是 worker 写好的平台级缓存包，页面文案已说明这是全平台口径（非名下
// 数据），三个 portal 角色的 Casbin 策略本就授了 GET /board，这里不再挂
// SupplierGuard。审计兜底中间件挂在组上：今天全是读接口，将来加写接口
// 自动进审计（middleware.Audit）。
func registerReadSideRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.ReadSide{}
	r := v1.Group("/nasub").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.ActiveGuard()).Use(nasubmw.Audit())
	{
		r.GET("/settlements/all", api.AllSettlements)
		r.GET("/board", api.Board)
	}
}
