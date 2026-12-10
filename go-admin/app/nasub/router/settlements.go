package router

import (
	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerSettlementsRouter)
}

// registerSettlementsRouter 结算：worker 每日按天按模型自动出账的账单面
// （只承载消耗）+ 管理端的结算写操作（勾选未结账单按汇率落结算单）。后台
// 面（/nasub/settlements：清单 / 账单明细 / 结算 / 结算单视图与修改）供
// 应商角色 SupplierGuard 挡在外面；工作台面（/nasub/portal/settlements，
// 供应商与子代理看自己的账单，行上带各自的结算字段）WorkbenchGuard +
// ActiveGuard，可见面由服务端写死为调用者。结算与结算单修改是写操作，组
// 上挂 Audit。单供应商清单挂在供应商路由（/nasub/suppliers/:id/…）。
func registerSettlementsRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.Settlements{}

	r := newGroup(v1, authMiddleware, "/nasub/settlements", nasubmw.SupplierGuard(), nasubmw.Audit())
	{
		r.GET("", api.List)
		r.GET("/:id/items", api.Items)
		r.GET("/:id/usages", api.BillUsages)
		r.POST("/settle", api.Settle)
		r.GET("/orders", api.OrderList)
		r.GET("/orders/:id", api.Order)
		r.PUT("/orders/:id", api.UpdateOrder)
		r.POST("/recompute", api.RecomputeDay)
	}

	portal := newGroup(v1, authMiddleware, "/nasub/portal/settlements", nasubmw.WorkbenchGuard(), nasubmw.ActiveGuard())
	{
		portal.GET("", api.PortalSettlements)
		portal.GET("/:id/items", api.PortalItems)
		portal.GET("/:id/usages", api.PortalBillUsages)
	}
}
