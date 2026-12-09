package router

import (
	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerSubSuppliersRouter)
}

// registerSubSuppliersRouter 子供应商管理（管理端面）：**全量**清单/编辑/
// 启停——所有人的子供应商（供应商在工作台建的名下账号全列出来，谁建的
// 都管；创建的唯一入口仍在工作台，见 portal_sub_suppliers.go 的自建口径
// 一组 handler）。SupplierGuard 挡供应商，写操作经 Audit 留痕。
func registerSubSuppliersRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.SubSuppliers{}

	admin := newGroup(v1, authMiddleware, "/nasub/sub-suppliers", nasubmw.SupplierGuard(), nasubmw.Audit())
	{
		admin.GET("", api.List)
		admin.PUT("/:id", api.Update)
		admin.POST("/:id/status", api.Status)
	}
}
