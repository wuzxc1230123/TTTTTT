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

// registerReadSideRouter 读侧（共享）：结账/数据预警。scope 由
// data_scope + profile 决定（§4.4；预警仅后台菜单可达）。审计表只写不读
// （/auditlogs 查询链路已随「操作记录」页下线，需要时直查数据库）。
func registerReadSideRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.ReadSide{}
	r := v1.Group("/nasub").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole())
	{
		r.GET("/settlements", api.OwnSettlements)
		r.GET("/settlements/all", api.AllSettlements)
		r.GET("/alerts", api.DataAlerts)
	}
}
