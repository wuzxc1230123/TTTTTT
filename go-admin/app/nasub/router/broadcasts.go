package router

import (
	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"
	"go-admin/common/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerBroadcastsRouter)
}

// registerBroadcastsRouter 播报：两个面分开挂——
//
//   - 管理面（增改启停删）：后台专用，SupplierGuard 挡供应商，写操作经
//     Audit 留痕；
//   - 取用面（/active 生效播报）：导航栏播报条的数据源，管理员与工作台
//     供应商都看，不挂 SupplierGuard；casbin 对工作台三角色授 GET
//     （1807300000000），平台 admin 账号在 AuthCheckRole 里豁免 Enforce。
func registerBroadcastsRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.Broadcasts{}

	admin := v1.Group("/nasub/broadcasts").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.SupplierGuard()).Use(nasubmw.Audit())
	{
		admin.GET("", api.List)
		admin.POST("", api.Create)
		admin.PUT("/:id", api.Update)
		admin.POST("/:id/status", api.Status)
		admin.DELETE("/:id", api.Remove)
	}

	active := v1.Group("/nasub/broadcasts").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.ActiveGuard()).Use(nasubmw.Audit())
	{
		active.GET("/active", api.Active)
	}
}
