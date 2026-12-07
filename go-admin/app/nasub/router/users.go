package router

import (
	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/common/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerUsersRouter)
}

// registerUsersRouter 供应商身份管理（后台，SupplierGuard 保护）。创建即
// 一步建号并赋工作台角色；已有账号仍可经 POST /:id/supplier 设为供应商。
func registerUsersRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.Suppliers{}
	r := v1.Group("/nasub/users").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.SupplierGuard()).Use(nasubmw.Audit())
	{
		r.GET("", api.ListSuppliers)
		r.POST("", api.CreateSupplier)
		// 修改：昵称/密码（空 = 不改）/类型 1↔2（联动工作台角色）。
		r.PUT("/:id", api.UpdateSupplier)
		r.POST("/:id/supplier", api.MakeSupplier)
		r.DELETE("/:id/supplier", api.UnmakeSupplier)
		// 启停：翻 sys_user.status（"2" 启用 / "1" 停用）。框架登录按
		// status='2' 过滤，停用即登录被拒；供应商可达的接口挂 ActiveGuard
		// 兜住已签发的旧 JWT。
		r.POST("/:id/status", api.SetSupplierStatus)
		// 登记结账动的是钱：敏感操作、审计留痕（结算分析 P1④）。
		r.POST("/:id/settlements", api.RecordSettlement)
		r.GET("/:id/settlements", api.ListSettlements)
		r.GET("/:id/settle-items", api.GetSettleItems)
		r.GET("/:id/settle-items/:billId/channels", api.GetSettleBillChannels)
		r.GET("/:id/statement", api.ExportStatement)
		// 折扣直调（折扣弹窗）：读/设定/恢复分组价。设定与恢复动的都是计价
		// （落一条管理员已通过记录 / 作废该组全部已通过记录），服务层审计留痕。
		ur := apis.UserRates{}
		r.GET("/:id/rates", ur.GetUserRates)
		r.PUT("/:id/rates", ur.SetUserRate)
		r.DELETE("/:id/rates/:groupId", ur.ResetUserRate)
	}
}
