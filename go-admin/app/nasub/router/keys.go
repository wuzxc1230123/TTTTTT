package router

import (
	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/app/nasub/apis"
	nasubmw "go-admin/app/nasub/middleware"
)

func init() {
	routerCheckRole = append(routerCheckRole, registerSupplyKeysRouter)
}

// registerSupplyKeysRouter 上传密钥：供应商工作台专用一个面（仅上传），
// WorkbenchGuard 挡没有工作台身份的账号（供应商/子供应商之外的都进不来，
// admin 也不例外），ActiveGuard 挡停用账号，写操作经 Audit 留痕。
func registerSupplyKeysRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.SupplyKeys{}

	wb := newGroup(v1, authMiddleware, "/nasub/keys", nasubmw.WorkbenchGuard(), nasubmw.ActiveGuard(), nasubmw.Audit())
	{
		wb.POST("", api.Create)
		wb.GET("", api.List)
		wb.GET("/:submitId/channels", api.Channels)
		wb.GET("/:submitId/logs", api.Logs)
		// 生命周期（body 定位——gin 同层只能有一个通配符，查询面已占 :submitId）
		wb.POST("/status", api.KeyStatus)
		wb.PUT("/content", api.KeyContent)
		wb.POST("/channel-test", api.TestRow)
		// 提交级测试（异步两段式）：start 立即回任务号，status 轮询结论——
		// 单次渠道测试最坏 120s，请求不等结果。同样 body/查询定位，不占
		// :submitId 层。
		wb.POST("/channel-test/start", api.TestStart)
		wb.GET("/channel-test/status", api.TestStatus)
	}

	// 上号选项（上传页分类候选）：工作台自己的门——channel-types 是管理面
	// 路由（SupplierGuard 挡供应商），供应商拿候选必须走这里。独立路径而非
	// /nasub/keys/options：gin 的静态段与 :submitId 通配同层冲突会 panic。
	opts := newGroup(v1, authMiddleware, "/nasub/upload-options", nasubmw.WorkbenchGuard(), nasubmw.ActiveGuard())
	{
		opts.GET("", api.Options)
	}

	// 请求日志（工作台「渠道 · 请求日志」页）：家族口径的平铺明细——
	// 供应商=自己+名下子供应商，子供应商=仅自己（服务端 ownerScope 写
	// 死）。独立路径而非 /nasub/keys/logs：静态段与 :submitId 通配同层冲
	// 突会 panic。只读，GET 不进审计。
	plogs := newGroup(v1, authMiddleware, "/nasub/portal/logs", nasubmw.WorkbenchGuard(), nasubmw.ActiveGuard())
	{
		plogs.GET("", api.PortalLogs)
		plogs.GET("/mine", api.OwnPortalLogs)
	}

	// 家族成员（「请求日志」「密钥管理」两页的提交人筛选项）：自己 + 名
	// 下子供应商，只读小端点。
	family := newGroup(v1, authMiddleware, "/nasub/portal/family", nasubmw.WorkbenchGuard(), nasubmw.ActiveGuard())
	{
		family.GET("", api.Family)
	}

	// 全量分类目录（「密钥管理」页分类筛选候选）：复用管理面的 List 处理
	// 器（启用 + 停用全出），但门是工作台自己的——channel-types 是管理面
	// 路由（SupplierGuard 挡供应商），筛选看的是历史提交，分类退场也要能
	// 筛，不能像 upload-options 那样只回接得了单的白名单。只读，GET 不进
	// 审计。独立路径而非 /nasub/keys/*：静态段与 :submitId 通配同层冲突会
	// panic。
	types := newGroup(v1, authMiddleware, "/nasub/channel-type-options", nasubmw.WorkbenchGuard(), nasubmw.ActiveGuard())
	{
		types.GET("", apis.ChannelTypes{}.List)
	}
}
