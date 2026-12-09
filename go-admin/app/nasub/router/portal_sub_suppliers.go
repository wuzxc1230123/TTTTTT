package router

import (
	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerPortalSubSuppliersRouter)
}

// registerPortalSubSuppliersRouter 工作台「子供应商管理」：供应商自己发展
// 名下子供应商（创建/清单/编辑/启停）。门是工作台一套（Workbench 挡无档
// 案账号、Active 挡停用账号、写操作 Audit 留痕）；「谁配进这扇门」由
// casbin 说了算——1849000000000 只给 nasub_portal（供应商）授策略行，
// 子供应商没有行、直调即 403，服务层再以档案层级兜一道（子供应商不能
// 再养子供应商）。handler 是自建口径的一组（PortalList/PortalUpdate/
// PortalStatus）：范围硬限 create_by = 当前调用者——与管理端全量清单
// （sub_suppliers.go，所有人的子供应商）各走各的。
func registerPortalSubSuppliersRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.SubSuppliers{}

	portal := newGroup(v1, authMiddleware, "/nasub/portal/sub-suppliers", nasubmw.WorkbenchGuard(), nasubmw.ActiveGuard(), nasubmw.Audit())
	{
		portal.GET("", api.PortalList)
		portal.POST("", api.Create)
		portal.PUT("/:id", api.PortalUpdate)
		portal.POST("/:id/status", api.PortalStatus)
	}
}
