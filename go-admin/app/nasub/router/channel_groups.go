package router

import (
	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"
	"go-admin/common/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerChannelGroupsRouter)
}

// registerChannelGroupsRouter 渠道分组（后台，SupplierGuard 保护）：渠道
// 类型归组共用结算折扣并限定可用模型范围。增删改均需一次性 proof
//（channelgroups.save）；改折扣/范围只影响下一张账。
func registerChannelGroupsRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.ChannelGroups{}
	r := v1.Group("/nasub/channel-groups").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.SupplierGuard()).Use(nasubmw.Audit())
	{
		r.GET("", api.List)
		r.POST("", nasubmw.RequireProof("channelgroups.save"), api.Create)
		r.PUT("/:id", nasubmw.RequireProof("channelgroups.save"), api.Update)
		r.PUT("/:id/status", nasubmw.RequireProof("channelgroups.save"), api.Status)
		r.DELETE("/:id", nasubmw.RequireProof("channelgroups.save"), api.Remove)
	}
}
