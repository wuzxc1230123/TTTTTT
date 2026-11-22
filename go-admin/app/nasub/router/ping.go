package router

import (
	"go-admin/app/nasub/apis"

	"github.com/gin-gonic/gin"
)

func init() {
	routerNoCheckRole = append(routerNoCheckRole, registerPingRouter)
	routerNoCheckRole = append(routerNoCheckRole, registerDialectsRouter)
}

// registerPingRouter 是免鉴权探针。它存在的第一个用途是实测 NoCheckRole
// 组在引擎级中间件下的行为——WithContextDb 对未配置 Host 的取库、Sentinel
// 对该路径的限流——即设计文档 §4.3 的 C2 验证项；后续 brand 等公开路由沿
// 用同一个组。
func registerPingRouter(v1 *gin.RouterGroup) {
	api := apis.Ping{}
	r := v1.Group("/nasub")
	{
		r.GET("/ping", api.Ping)
	}
}

// registerDialectsRouter 是号池方言清单：公开只读元数据（类型名与能力
// 说明），号池表单的类型下拉从它动态生成。挂在 NoCheckRole 组——该元数据
// 无敏感信息，且避开 pools 角色组的中间件后置链（登录流方言的表单在会话
// 过期时也需要能拉到类型清单渲染）。
func registerDialectsRouter(v1 *gin.RouterGroup) {
	api := apis.Pools{}
	r := v1.Group("/nasub")
	{
		r.GET("/pool-dialects", api.Dialects)
	}
}
