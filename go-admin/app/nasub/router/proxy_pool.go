package router

import (
	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"
	"go-admin/common/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerProxyPoolRouter)
}

// registerProxyPoolRouter 代理池（后台，SupplierGuard 保护）：出口代理的
// 集中管理 + 心跳保状态（worker 定期探测）。入库与删除需一次性 proof
//（proxypool.save）；列表只读。本期只做池子管理，不接业务分配。
func registerProxyPoolRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.ProxyPool{}
	r := v1.Group("/nasub/proxy-pool").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.SupplierGuard()).Use(nasubmw.Audit())
	{
		r.GET("", api.List)
		r.POST("", api.Create)
		r.DELETE("/:id", api.Remove)
	}
}
