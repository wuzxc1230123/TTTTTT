package router

import (
	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/common/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerRatesRouter)
}

// registerRatesRouter 特殊折扣申请的两侧路由。后台侧挂在 SupplierGuard
// 后面（审批是管理员动作）；工作台侧与 subs.go 同款——调用者是供应商，
// 不挂 SupplierGuard，可达性交给 Casbin（策略只发供应商角色）。
func registerRatesRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.RateApplies{}
	admin := v1.Group("/nasub/rate-applies").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.SupplierGuard()).Use(nasubmw.Audit())
	{
		admin.GET("", api.ListRateApplies)
		// 审批动的是计价：服务端校验待审批状态与创建链可达（Reachable），
		// 前端审批前弹窗二次确认。曾计划做密码二次验证（purpose 白名单），
		// 未落地、已放弃——注释不再声称它存在。
		admin.POST("/:id/review", api.ReviewRateApply)
	}
	portal := v1.Group("/nasub/portal/rate-applies").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.ActiveGuard()).Use(nasubmw.Audit())
	{
		portal.GET("", api.ListOwnRateApplies)
		// 折扣信息：名下渠道绑定的启用分组一行一条（分组折扣/生效折扣/待审批）
		portal.GET("/groups", api.ListOwnRateGroups)
		// 发起申请只是提交待审批记录，不动任何现价
		portal.POST("", api.CreateRateApply)
	}
}
