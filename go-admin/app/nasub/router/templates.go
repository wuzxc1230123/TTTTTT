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
// 保存与快捷启停需一次性 proof（与站点一致，§4.4）。
func registerTemplatesRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.Templates{}
	r := v1.Group("/nasub/templates").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.SupplierGuard()).Use(nasubmw.Audit())
	{
		r.GET("", api.GetPage)
		r.GET("/:id", api.Get)
		r.POST("", nasubmw.RequireProof("template.save"), api.Insert)
		r.PUT("/:id", nasubmw.RequireProof("template.save"), api.Update)
		r.PUT("/:id/status", nasubmw.RequireProof("template.save"), api.Status)
		r.DELETE("/:id", api.Remove)
	}
}
