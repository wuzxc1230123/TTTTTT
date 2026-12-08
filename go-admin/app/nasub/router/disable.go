package router

import (
	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerDisableRouter)
}

// registerDisableRouter 停用分组/模板的影响面预览与级联停用（后台，
// SupplierGuard 保护；授权给谁由 Casbin 决定——种子按「已能启停分组/模板的
// 角色同步获得」）。预览只读；级联停用是敏感操作、审计留痕。
func registerDisableRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.Disable{}
	r := newGroup(v1, authMiddleware, "/nasub", nasubmw.SupplierGuard(), nasubmw.Audit())
	{
		r.GET("/disable-impact/:kind/:id", api.Impact)
		r.POST("/disable-cascade/:kind/:id", api.Cascade)
	}
}
