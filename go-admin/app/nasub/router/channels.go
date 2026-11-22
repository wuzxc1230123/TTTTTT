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
	r := v1.Group("/nasub").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole())
	{
		r.GET("/channels", api.GetChannelsList)
		r.POST("/channels", nasubmw.RequireProof("channel.save"), api.InsertChannel)
		r.GET("/channels/:id", api.GetChannel)
		r.POST("/channels/:id/test", api.TestChannel)
		r.POST("/channels/:id/status", nasubmw.RequireProof("channel.save"), api.SetChannelStatus)
		// 修改渠道密钥：敏感操作，与上号/启停同一道 proof
		r.PUT("/channels/:id/key", nasubmw.RequireProof("channel.save"), api.SetChannelKey)
		// 渠道结算折扣（每人每渠道各自定价）：动钱的配置，与上号同一道 proof
		r.PUT("/channels/:id/settle-rate", nasubmw.RequireProof("channel.save"), api.SetChannelRate)
		r.DELETE("/channels/:id", api.DeleteChannel)
		r.POST("/channels/:id/restore", api.RestoreChannel)
		r.POST("/channels/:id/placements/:pool_id/retry", api.RetryPlacement)
		r.DELETE("/channels/:id/placements/:pool_id", api.CancelPlacement)
		r.GET("/channel-types", api.ChannelTypes)
		r.GET("/pool-names", api.PoolNames)
	}
}
