package router

import (
	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerBoardRouter)
}

// registerBoardRouter 平台数据看板：读侧共享组（ActiveGuard）——控制台是
// 登录落点，管理员与工作台账号都看；GET 不进审计，Audit 挂组上为将来可
// 能的写接口兜底。
func registerBoardRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.Board{}

	r := newGroup(v1, authMiddleware, "/nasub", nasubmw.ActiveGuard(), nasubmw.Audit())
	{
		r.GET("/board", api.Get)
	}
}
