package router

import (
	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerTypeModelsRouter)
}

// registerTypeModelsRouter 可选模型配置（后台，SupplierGuard 保护）：按供应商
// 类型配置模板可选的模型清单。保存与「解除限制」是同一写路径（空清单删行），
// 均为敏感操作、审计留痕。
func registerTypeModelsRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.TypeModels{}
	r := newGroup(v1, authMiddleware, "/nasub/type-models", nasubmw.SupplierGuard(), nasubmw.Audit())
	{
		r.GET("", api.List)
		r.PUT("/:channel_type", api.Save)
	}
}
