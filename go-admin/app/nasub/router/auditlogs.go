package router

import (
	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/common/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerAuditLogsRouter)
}

// registerAuditLogsRouter 操作日志查询（后台专用）：供货管理菜单的
// 「操作日志」页数据源。供应商账号由 SupplierGuard 硬边界拒绝（与站点/
// 模板同一道防线），Casbin 只授给后台两个角色——工作台看不见这一页。
func registerAuditLogsRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.AuditLogs{}
	r := v1.Group("/nasub").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.SupplierGuard())
	{
		r.GET("/auditlogs", api.GetPage)
	}
}
