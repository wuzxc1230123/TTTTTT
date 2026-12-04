package router

import (
	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/common/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerChannelsRouter)
}

// registerChannelsRouter 渠道（上号）路由：门户与后台共用（设计文档 §4.3）。
// 供应商能到达哪些由 Casbin 白名单决定（种子只授工作台 API）。上号与启停
// 是敏感操作，先过 proof（channel.save）。
func registerChannelsRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.Channels{}
	r := v1.Group("/nasub").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.Audit())
	{
		r.GET("/channels", api.GetChannelsList)
		// 上号：供应商（工作台自己的账号）免 proof——会话已验过同一密码；
		// 管理员保留二次验证
		r.POST("/channels", nasubmw.RequireProofUnlessSupplier("channel.save"), api.InsertChannel)
		r.POST("/channels/:id/test", api.TestChannel)
		// 直接测官方（不经 New API，本地实现；经渠道出口代理验证密钥本身）
		r.POST("/channels/:id/test-direct", api.TestChannelDirect)
		// 启停：后台侧的开关（工作台只读）；供应商有 casbin 权限，随上号一并豁免
		r.POST("/channels/:id/status", nasubmw.RequireProofUnlessSupplier("channel.save"), api.SetChannelStatus)
		// 修改渠道密钥：敏感操作，与上号/启停同一道 proof（供应商随上号一并豁免）
		r.PUT("/channels/:id/key", nasubmw.RequireProofUnlessSupplier("channel.save"), api.SetChannelKey)
		r.POST("/channels/:id/placements/:pool_id/retry", api.RetryPlacement)
		r.GET("/channel-types", api.ChannelTypes)
		r.GET("/pool-names", api.PoolNames)
	}
}
