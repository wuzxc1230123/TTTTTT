package router

import (
	"go-admin/app/nasub/apis"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerSecurityRouter)
}

// registerSecurityRouter proof 签发（登录即可，校验的是本人密码）。
func registerSecurityRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.Security{}
	r := v1.Group("/nasub/security").Use(authMiddleware.MiddlewareFunc())
	{
		r.POST("/proof", api.Proof)
	}
}

// registerPoolsRouter 的中间件在 pools.go 里定义；此文件只为 security。
