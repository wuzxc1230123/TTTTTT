package router

import (
	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/common/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerTypeModelsRouter)
}

// registerTypeModelsRouter 可选模型配置（后台，SupplierGuard 保护）：按供应商
// 类型配置模板可选的模型清单。保存与「解除限制」是同一写路径（空清单删行），
// 都需一次性 proof（typemodels.save）。
func registerTypeModelsRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.TypeModels{}
	r := v1.Group("/nasub/type-models").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.SupplierGuard()).Use(nasubmw.Audit())
	{
		r.GET("", api.List)
		r.PUT("/:channel_type", nasubmw.RequireProof("typemodels.save"), api.Save)
	}
}
