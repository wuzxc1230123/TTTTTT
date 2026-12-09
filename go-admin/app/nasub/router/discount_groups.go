package router

import (
	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerDiscountGroupsRouter)
}

// registerDiscountGroupsRouter 折扣分组：后台专用的逐模型折扣目录
// （组本身的增改启停 + 明细的整批读写），SupplierGuard 挡供应商，写操作
// 经 Audit 留痕。
func registerDiscountGroupsRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.DiscountGroups{}

	admin := newGroup(v1, authMiddleware, "/nasub/discount-groups", nasubmw.SupplierGuard(), nasubmw.Audit())
	{
		admin.GET("", api.List)
		admin.POST("", api.Create)
		admin.PUT("/:id", api.Update)
		admin.POST("/:id/status", api.Status)
		admin.GET("/:id/details", api.Details)
		admin.PUT("/:id/details", api.SaveDetails)
	}
}
