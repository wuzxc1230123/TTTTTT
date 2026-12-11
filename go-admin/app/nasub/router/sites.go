package router

import (
	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerSitesRouter)
}

// registerSitesRouter 站点管理：后台专用一个面（增改启停测试），SupplierGuard
// 挡供应商，写操作（含测试这类触发真实联网的）经 Audit 留痕。
func registerSitesRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.Sites{}

	admin := newGroup(v1, authMiddleware, "/nasub/sites", nasubmw.SupplierGuard(), nasubmw.Audit())
	{
		admin.GET("", api.List)
		admin.POST("", api.Create)
		admin.PUT("/:id", api.Update)
		admin.POST("/:id/status", api.Status)
		admin.POST("/:id/test", api.Test)
		admin.GET("/:id/test/status", api.TestStatus)
		admin.POST("/:id/log-backfill", api.LogBackfill)
		admin.GET("/:id/push-rules", api.ListRules)
		admin.POST("/:id/push-rules", api.AddRule)
		admin.PUT("/:id/push-rules/:rid", api.UpdateRule)
		admin.POST("/:id/push-rules/status", api.RuleStatus)
		admin.GET("/:id/groups", api.Groups)
		admin.GET("/:id/models", api.SiteModels)
	}
}
