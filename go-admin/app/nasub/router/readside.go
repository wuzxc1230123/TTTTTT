package router

import (
	"go-admin/app/nasub/apis"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/common/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerReadSideRouter)
}

// registerReadSideRouter 读侧（共享）：日志/结账/审计。scope 由
// data_scope + profile + nasub:logs:scopeAll 决定（§4.4）。
func registerReadSideRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.ReadSide{}
	r := v1.Group("/nasub").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole())
	{
		r.GET("/logs", api.LogsPage)
		r.GET("/logs/groups", api.LogsGroups)
		r.GET("/logs/export", api.LogsExport)
		r.GET("/settlements", api.OwnSettlements)
		r.GET("/settlements/all", api.AllSettlements)
		r.GET("/auditlogs", api.AuditLogsPage)
	}
}
