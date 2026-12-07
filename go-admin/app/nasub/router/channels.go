package router

import (
	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/common/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerChannelsRouter)
}

// registerChannelsRouter 渠道（上号）路由：门户与后台共用（设计文档 §4.3）。
// 供应商能到达哪些由 Casbin 白名单决定（种子只授工作台 API）。上号与启停
// 是敏感操作，审计中间件留痕。WorkbenchGuard 与后台各组的 SupplierGuard
// 相对：穿着工作台角色却没有供应商档案的账号（取消供应商身份后仍在有效
// 期的旧令牌）在这里被拒，拒绝自带一条审计。
func registerChannelsRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.Channels{}
	r := v1.Group("/nasub").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole()).
		Use(nasubmw.WorkbenchGuard()).Use(nasubmw.ActiveGuard()).Use(nasubmw.Audit())
	{
		r.GET("/channels", api.GetChannelsList)
		// 批次意图与子表/远端状态未收敛的渠道（失联渠道页的对账口径）
		r.GET("/channels/lost-sync", api.LostSync)
		// 全量复刻：一次性批量回读全部站点的渠道实况（管理员触发，
		// worker 的复刻执行器按站点×页铺开；同一时刻一个任务）
		r.POST("/channels/resync", api.ResyncStart)
		r.GET("/channels/resync", api.ResyncStatus)
		// 上传主表（批次）列表：管理端「上号」页的主表视图；子表渠道明细经
		// /channels?supply_id= 取（同一可见范围语义，随 Caller 划定）
		r.GET("/supplies", api.Supplies)
		// 批次启停：主表意图先行（同事务级联子表），敏感操作、审计留痕
		r.POST("/supplies/:id/status", api.SetSupplyStatus)
		// 上号：供应商（工作台自己的账号）与管理员同一入口
		r.POST("/channels", api.InsertChannel)
		r.POST("/channels/:id/test", api.TestChannel)
		// 直接测官方（不经 New API，本地实现；经渠道出口代理验证密钥本身）
		r.POST("/channels/:id/test-direct", api.TestChannelDirect)
		// 启停：后台侧的开关（工作台只读）；供应商有 casbin 权限，随上号一并豁免
		r.POST("/channels/:id/status", api.SetChannelStatus)
		// 失联渠道页的裁决动作：采纳站点现状 / 以本系统为准（重申意图）
		r.POST("/channels/:id/adopt-remote", api.AdoptRemote)
		r.POST("/channels/:id/reassert", api.ReassertStatus)
		// 修改渠道密钥：敏感操作、审计留痕
		r.PUT("/channels/:id/key", api.SetChannelKey)
		r.POST("/channels/:id/placements/:pool_id/retry", api.RetryPlacement)
		r.GET("/channel-types", api.ChannelTypes)
		r.GET("/pool-names", api.PoolNames)
	}
}
