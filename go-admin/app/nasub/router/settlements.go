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

// registerSettlementsRouter 结算记录：worker 每日按天按模型自动出账的账
// 单面 + 管理端的「标记结算」写操作。后台面（/nasub/settlements，清单 +
// 逐模型明细 + 标记结算）SupplierGuard 挡供应商；工作台面（/nasub/portal/
// settlements，供应商与子代理看自己的账单与结算锚点）WorkbenchGuard +
// ActiveGuard，可见面由服务端写死为调用者。标记结算是写操作，组上挂
// Audit。单供应商清单挂在供应商路由（/nasub/suppliers/:id/…）。
func registerSettlementsRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.Settlements{}

	r := newGroup(v1, authMiddleware, "/nasub/settlements", nasubmw.SupplierGuard(), nasubmw.Audit())
	{
		r.GET("", api.List)
		r.GET("/:id/items", api.Items)
		r.POST("/mark", api.MarkSettled)
		r.POST("/recompute", api.RecomputeDay)
	}

	portal := newGroup(v1, authMiddleware, "/nasub/portal/settlements", nasubmw.WorkbenchGuard(), nasubmw.ActiveGuard())
	{
		portal.GET("", api.PortalSettlements)
		portal.GET("/:id/items", api.PortalItems)
	}
}
