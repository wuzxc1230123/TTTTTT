package router

import (
	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerUpstreamGrantsRouter)
}

// registerUpstreamGrantsRouter 上游域名特批名单（后台，SupplierGuard 保护，
// 方案决策点 D5）：供应商粘贴的 Azure/AWS 官方域之外的地址，管理员逐 host
// 特批、事由留痕；授予与撤销都写审计。供应商账号被 SupplierGuard 挡在门外，
// casbin 不给工作台角色授这三条。
func registerUpstreamGrantsRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.UpstreamGrants{}
	r := newGroup(v1, authMiddleware, "/nasub/upstream-grants", nasubmw.SupplierGuard(), nasubmw.Audit())
	{
		r.GET("", api.List)
		r.POST("", api.Create)
		r.DELETE("/:id", api.Remove)
	}
}
