package router

import (
	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/common/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerTemplatesRouter)
}

// registerTemplatesRouter 模板管理（后台，SupplierGuard 保护；授权给谁由
// Casbin 决定——种子只给「全部数据」模板，可按需再配给名下管理员）。
// 保存与快捷启停需一次性 proof（与站点一致，§4.4）。无删除接口：模板
// 只增不删，不要的模板停用即可（1802200000000 下线删除面）。
func registerTemplatesRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.Templates{}
	r := v1.Group("/nasub/templates").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.SupplierGuard()).Use(nasubmw.Audit())
	{
		r.GET("", api.GetPage)
		r.GET("/:id", api.Get)
		r.POST("", api.Insert)
		r.PUT("/:id", api.Update)
		r.PUT("/:id/status", api.Status)
	}
}
