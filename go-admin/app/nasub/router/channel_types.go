package router

import (
	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerChannelTypesRouter)
}

// registerChannelTypesRouter 渠道分类目录：纯后台的目录维护面（模型配置
// 的菜单与批量添加校验、站点推送规则的行序与默认行都以它为准），
// SupplierGuard 挡供应商，写操作经 Audit 留痕。
func registerChannelTypesRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.ChannelTypes{}

	admin := newGroup(v1, authMiddleware, "/nasub/channel-types", nasubmw.SupplierGuard(), nasubmw.Audit())
	{
		admin.GET("", api.List)
		admin.POST("", api.Add)
		admin.PUT("/:id", api.Update)
		admin.POST("/:id/status", api.Status)
	}
}
