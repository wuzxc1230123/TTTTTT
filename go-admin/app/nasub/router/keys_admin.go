package router

import (
	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerAdminKeysRouter)
}

// registerAdminKeysRouter 后台「密钥管理」：配置与运维目录的密钥清单与
// 运维面（全部供应商的提交 + 停启/撤下/重推/测试）。SupplierGuard 挡供应
// 商——工作台面（/nasub/keys，WorkbenchGuard）与这里互为反面；写操作经
// Audit 留痕。
func registerAdminKeysRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.AdminSupplyKeys{}

	admin := newGroup(v1, authMiddleware, "/nasub/admin/keys", nasubmw.SupplierGuard(), nasubmw.Audit())
	{
		admin.GET("", api.List)
		admin.GET("/:submitId/channels", api.Channels)
		admin.GET("/:submitId/logs", api.Logs)
		// 生命周期（body 定位——gin 同层只能有一个通配符，查询面已占 :submitId）
		admin.POST("/status", api.KeyStatus)
		admin.POST("/channel-test", api.TestRow)
		// 提交级测试（异步两段式）：start 立即回任务号，status 轮询结论——
		// 单次渠道测试最坏 120s，请求不等结果。同样 body/查询定位。
		admin.POST("/channel-test/start", api.TestStart)
		admin.GET("/channel-test/status", api.TestStatus)
	}

	// 渠道管理：跨提交跨站点的全局渠道清单（独立前缀，与密钥管理的
	// :submitId 层互不相扰）+ 行级启停（聚批摘钥/接回或渠道级 SetStatus，
	// 对账轮下发）
	channels := newGroup(v1, authMiddleware, "/nasub/admin/channels", nasubmw.SupplierGuard(), nasubmw.Audit())
	{
		channels.GET("", api.AllChannels)
		channels.POST("/status", api.ChannelStatus)
	}

	// 请求日志：跨提交跨站点的全局消费明细（平铺，续页游标——日志
	// 表不给总数）。只读，GET 不进审计（与看板同口径，Audit 挂组上为将来
	// 可能的写接口兜底不必要——本组纯读）。
	logs := newGroup(v1, authMiddleware, "/nasub/admin/logs", nasubmw.SupplierGuard())
	{
		logs.GET("", api.AdminLogs)
	}

	// 失联渠道：本地意图与站点现状未收敛的渠道行（推送收敛管道的对账页
	// ——一切正常时应为空）。只读：处置手段在渠道管理页（行级启停）与
	// 密钥管理页（撤下/重推），本页不设写接口，GET 不进审计（与上一组
	// 同口径）。
	lost := newGroup(v1, authMiddleware, "/nasub/admin/lost-channels", nasubmw.SupplierGuard())
	{
		lost.GET("", api.Lost)
	}

	// 渠道预警：worker 轮次写入的预警台账（一行 = 一个问题实例，指纹去重
	// + 销警）——失联页答「现在有什么不一致」，这里答「什么时候开始、
	// 复现多少次、是否平息」。只读，GET 不进审计。
	anomalies := newGroup(v1, authMiddleware, "/nasub/admin/anomalies", nasubmw.SupplierGuard())
	{
		anomalies.GET("", api.Anomalies)
	}
}
