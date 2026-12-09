package router

import (
	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerModelConfigsRouter)
}

// registerModelConfigsRouter 模型配置：纯后台的目录维护面（渠道类型 →
// 可选模型），SupplierGuard 挡供应商，写操作经 Audit 留痕。行内启停与
// 批量启停共用 /status（ids 一个即行内）。
func registerModelConfigsRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.ModelConfigs{}

	admin := newGroup(v1, authMiddleware, "/nasub/model-configs", nasubmw.SupplierGuard(), nasubmw.Audit())
	{
		admin.GET("", api.List)
		admin.POST("", api.BatchAdd)
		admin.POST("/status", api.Status)
	}
}
