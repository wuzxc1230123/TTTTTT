package router

import (
	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/common/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerUsersRouter)
}

// registerUsersRouter 供应商身份管理（后台，SupplierGuard 保护）。创建即
// 一步建号并赋工作台角色；已有账号仍可经 POST /:id/supplier 设为供应商。
func registerUsersRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.Suppliers{}
	r := v1.Group("/nasub/users").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.SupplierGuard())
	{
		r.GET("", api.ListSuppliers)
		r.POST("", api.CreateSupplier)
		r.POST("/:id/supplier", api.MakeSupplier)
		r.DELETE("/:id/supplier", api.UnmakeSupplier)
		// 登记结账动的是钱：与号池/模板/上号同一道 proof（结算分析 P1④）。
		r.POST("/:id/settlements", nasubmw.RequireProof("settlement.save"), api.RecordSettlement)
		r.GET("/:id/settlements", api.ListSettlements)
		r.GET("/:id/reconciliation", api.GetReconciliation)
		r.GET("/:id/settle-items", api.GetSettleItems)
		r.GET("/:id/statement", api.ExportStatement)
	}
}
