package router

import (
	"mime"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"

	"go-admin/app/admin/apis"
	"go-admin/common/middleware"
	"go-admin/common/middleware/handler"
)

func InitSysRouter(r *gin.Engine, authMiddleware *jwt.GinJWTMiddleware) *gin.RouterGroup {
	g := r.Group("")
	sysBaseRouter(g)
	// 静态文件
	sysStaticFileRouter(g)
	// 需要认证
	sysCheckRoleRouterInit(g, authMiddleware)
	return g
}

func sysBaseRouter(r *gin.RouterGroup) {
	r.GET("/info", handler.Ping)
}

func sysStaticFileRouter(r *gin.RouterGroup) {
	err := mime.AddExtensionType(".js", "application/javascript")
	if err != nil {
		return
	}
	// /static 含用户上传目录(uploadfile):以 CSP sandbox 服务,上传文件内
	// 即便混入 html/svg/脚本也不会在站内执行 —— 掐断存储型 XSS 的执行端。
	// nosniff 防止浏览器嗅探改判类型。图片作为 <img> 引用不受影响。
	//
	// 缓存头在 handler 里下发(middleware.NoCache 已放行 /static/):文件名是
	// UUID、写定不变,public+max-age 让头像等反复引用的资源吃到浏览器缓存;
	// Expires 显式清掉,NoCache 中间件历史上盖的 1970 不应再出现。c.File 底层
	// 的 http.ServeContent 仍按文件修改时间答复 If-Modified-Since(304)。
	staticHandler := func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Content-Security-Policy", "sandbox")
		c.Header("Cache-Control", "public, max-age=86400")
		c.Header("Expires", "")
		c.File("./static" + c.Param("filepath"))
	}
	r.GET("/static/*filepath", staticHandler)
	r.HEAD("/static/*filepath", staticHandler)
}

func sysCheckRoleRouterInit(r *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	v1 := r.Group("/api/v1")
	{
		v1.POST("/login", authMiddleware.LoginHandler)
		// GET /api/v1/refresh_token 已移除，原因见 issue #820：
		// 该接口用业务 token 即可换取新 token，而续期上限 MaxRefresh 依据的
		// orig_iat 在每次续期时被一并重置，上限永远无法到达 —— token 一旦泄
		// 露即等同于永久访问权。它此前还位于 CasbinExclude 中，任何角色的已
		// 登录用户都能调用，不受权限约束。
		//
		// 官方前端从未调用该接口（store 中的 refreshToken action 无人 dispatch），
		// 移除不影响正常使用。若确需无感续期，应在 go-admin-core 中区分
		// access token 与 refresh token 后重新实现，而非沿用此路由。
		//
		// 无感续期后来以滑动重签落地：common/middleware/sliding_token.go 在
		// token 过半衰期时经响应头 New-Token 下发新 token（带绝对上限
		// jwt.maxrefresh），前端 request.ts 拦截器自动换新——不要恢复本路由。
	}
	registerBaseRouter(v1, authMiddleware)
}

func registerBaseRouter(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware) {
	api := apis.SysMenu{}
	v1auth := v1.Group("").Use(authMiddleware.MiddlewareFunc()).Use(middleware.AuthCheckRole())
	{
		v1auth.GET("/roleMenuTreeselect/:roleId", api.GetMenuTreeSelect)
		//v1.GET("/menuTreeselect", api.GetMenuTreeSelect)
		v1auth.POST("/logout", handler.LogOut)
	}
}
