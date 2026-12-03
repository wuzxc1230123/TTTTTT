package router

import (
	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/common/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerReadSideRouter)
}

// registerReadSideRouter 读侧（共享）：结账/数据预警/平台看板。scope 由
// data_scope + profile 决定（§4.4）。结账两页是工作台自己的账（供应商只
// 见本人）；预警与看板是后台分站点业务口径，与 pools/templates 同一硬
// 边界——挂 SupplierGuard，误授 Casbin 也不放行（此前只靠菜单/Casbin
// 挡）。审计兜底中间件挂在组上：今天全是读接口，将来加写接口自动进
// 审计（middleware.Audit）。
func registerReadSideRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.ReadSide{}
	r := v1.Group("/nasub").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.Audit())
	{
		r.GET("/settlements", api.OwnSettlements)
		r.GET("/settlements/all", api.AllSettlements)
		r.GET("/alerts", nasubmw.SupplierGuard(), api.DataAlerts)
		r.GET("/board", nasubmw.SupplierGuard(), api.Board)
	}
}
