package router

import (
	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerChannelGroupsRouter)
}

// registerChannelGroupsRouter 渠道分组（后台，SupplierGuard 保护）：渠道
// 类型归组共用结算折扣并限定可用模型范围。增删改是敏感操作、审计留痕；
// 改折扣/范围只影响下一张账。
func registerChannelGroupsRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.ChannelGroups{}
	r := newGroup(v1, authMiddleware, "/nasub/channel-groups", nasubmw.SupplierGuard(), nasubmw.Audit())
	{
		r.GET("", api.List)
		r.POST("", api.Create)
		r.PUT("/:id", api.Update)
		r.PUT("/:id/status", api.Status)
		r.DELETE("/:id", api.Remove)
	}
}
