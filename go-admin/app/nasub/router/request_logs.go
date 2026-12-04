package router

import (
	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/common/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerRequestLogsRouter)
}

// registerRequestLogsRouter 请求日志查询：后台版（供货管理菜单，全可见集
// 口径，SupplierGuard 挡供应商）与工作台版（/nasub/portal/…，归属由服务端
// 写死为调用者本人，供应商就是调用者，故不挂 SupplierGuard）。两组都只读，
// 无写操作，所以不挂 Audit。
func registerRequestLogsRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	admin := apis.RequestLogs{}
	r := v1.Group("/nasub").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.SupplierGuard())
	{
		r.GET("/request-logs/supplies", admin.Supplies)
		r.GET("/request-logs", admin.List)
	}
	own := apis.RequestLogOwn{}
	p := v1.Group("/nasub/portal/request-logs").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole())
	{
		p.GET("/supplies", own.OwnSupplies)
		p.GET("", own.OwnList)
	}
}
