package router

import (
	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/common/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerPoolsRouter)
}

// registerPoolsRouter 号池管理（后台）。三层防线的最内层在这里：SupplierGuard
// 拒绝供应商身份，与角色/Casbin 配置无关（设计文档 D12/v1.4）；保存与删除
// 还需一次性 proof（P1 密码版，§4.4）。
func registerPoolsRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.Pools{}
	r := v1.Group("/nasub/pools").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.SupplierGuard())
	{
		r.GET("", api.GetPage)
		r.GET("/:id", api.Get)
		r.GET("/:id/groups", api.Groups)
		r.POST("", nasubmw.RequireProof("pool.save"), api.Insert)
		r.PUT("/:id", nasubmw.RequireProof("pool.save"), api.Update)
		r.POST("/test", api.Test)
		r.GET("/:id/sync", api.GetSync)
		r.PUT("/:id/sync", api.SetSync)
		r.POST("/:id/sync/reset", nasubmw.RequireProof("pool.sync_reset"), api.ResetSync)
		r.GET("/:id/conflicts", api.ListConflicts)
		r.POST("/:id/conflicts/resolve", api.ResolveConflict)
	}
}
