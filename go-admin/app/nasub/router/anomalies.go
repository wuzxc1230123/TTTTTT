package router

import (
	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/common/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerAnomaliesRouter)
}

// registerAnomaliesRouter 同步异常台账：供货管理的后台只读页（SupplierGuard
// 挡供应商——台账是运营的对账面，供应商的问题经失联渠道/请求日志看）。无
// 写操作，不挂 Audit。
func registerAnomaliesRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.Anomalies{}
	r := v1.Group("/nasub").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.SupplierGuard())
	{
		r.GET("/channel-anomalies", api.List)
	}
}
