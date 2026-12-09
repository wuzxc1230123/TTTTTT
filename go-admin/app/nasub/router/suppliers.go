package router

import (
	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerSuppliersRouter)
}

// registerSuppliersRouter 供应商管理：后台专用一个面（清单/创建/编辑/启停），
// SupplierGuard 挡供应商，写操作经 Audit 留痕。行上「结算」弹窗的账单清单
// 也挂这里（只读，走 Settlements 的 handler）。
func registerSuppliersRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.Suppliers{}
	settle := apis.Settlements{}

	admin := newGroup(v1, authMiddleware, "/nasub/suppliers", nasubmw.SupplierGuard(), nasubmw.Audit())
	{
		admin.GET("", api.List)
		admin.POST("", api.Create)
		admin.PUT("/:id", api.Update)
		admin.POST("/:id/status", api.Status)
		// 单供应商的结算账单（只读）：Audit 中间件只登记写操作，读端点
		// 挂在同一 group 不产生审计噪音。
		admin.GET("/:id/settlements", settle.SupplierSettlements)
	}
}
