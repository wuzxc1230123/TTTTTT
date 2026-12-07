package router

import (
	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/common/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerSubsRouter)
}

// registerSubsRouter 总代的子供应商管理（工作台侧）。这是挂在供应商工作台
// 名下的接口，调用者是供应商——与 users.go 相反，这里不能挂 SupplierGuard
// （那道硬边界拒绝一切有档案的调用者）；「仅总代」由两层把守：Casbin 只给
// nasub_portal_master 角色发了策略，服务内再校验调用者档案的层级（防
// rolekey=admin 之类的旁路直调）。
func registerSubsRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.Suppliers{}
	r := v1.Group("/nasub/portal/subs").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.ActiveGuard()).Use(nasubmw.Audit())
	{
		r.GET("", api.ListSubSuppliers)
		r.POST("", api.CreateSubSupplier)
		// 修改：昵称/密码（空 = 不改）；仅名下 level=3，类型不可改。
		r.PUT("/:id", api.UpdateSubSupplier)
		// 启停：翻 sys_user.status——框架登录按 status='2' 取账号，停用即
		// 登录被拒；旧 JWT 由本组的 ActiveGuard 每请求拦下。仅名下 level=3。
		r.POST("/:id/status", api.SetSubSupplierStatus)
	}
}
