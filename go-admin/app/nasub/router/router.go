package router

import (
	"context"
	"os"

	"github.com/gin-gonic/gin"
	jwt "github.com/go-admin-team/go-admin-core/v2/jwtauth"
	log "github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk"

	"go-admin/app/nasub/programapi"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/setup"
	"go-admin/app/nasub/worker"
	common "go-admin/common/middleware"
)

var (
	routerNoCheckRole = make([]func(*gin.RouterGroup), 0)
	routerCheckRole   = make([]func(v1 *gin.RouterGroup, authMiddleware *jwt.GinJWTMiddleware), 0)
)

// InitRouter nasub 路由初始化，由 cmd/api 经 AppRouters 调用。
func InitRouter() {
	var r *gin.Engine
	h := sdk.Runtime.GetEngine()
	if h == nil {
		log.Fatal("not found engine...")
		os.Exit(-1)
	}
	switch h := h.(type) {
	case *gin.Engine:
		r = h
	default:
		log.Fatal("not support other engine")
		os.Exit(-1)
	}

	// 路由挂载前 fail-fast（设计文档 §4.7）：主密钥 / Mongo 必配 / 多租户互斥。
	setup.Validate()

	// 构建运行时（主密钥盒 / Mongo 懒连接 / 打开已存站点）。校验失败在上面
	// 已经退出；这里剩下的错误是主密钥核对不过（库内凭据不是这把钥匙封的），
	// 同样终止——站点打不开按站点降级，走不到这里。
	if err := runtime.Setup(context.Background()); err != nil {
		log.Fatalf("nasub: %v", err)
		os.Exit(1)
	}

	// 后台任务（推送/行刷新/日志同步/站点重试）在单写者锁下运行：拿不到锁
	// 的副本只服务读路径（设计文档 D8/§4.6）。停函数挂进 BeforeExit 钩子
	// （HTTP 关停之后执行）：SIGTERM 走有序交接——advisory lock 释放、
	// fencing 租约让出、Asynq 优雅退出——而不是硬切后等下一个写者熬满
	// 租约 TTL。
	stopWorker := worker.Start(context.Background())
	sdk.Runtime.SetShutdown(func(ctx context.Context) {
		stopWorker()
	})

	// the jwt middleware: shared instance InitMiddleware built at startup,
	// not one built here per module (see common/middleware.GetAuthMiddleware).
	authMiddleware := common.GetAuthMiddleware()

	// 程序 API（new-api 兼容路径，ptl_ Bearer）挂在根上，不在 /api/v1 下：
	// 兼容本身就是要点（D4）。它自带鉴权与限速，绝不挂 JWT。
	programapi.Register(r)

	noCheckRoleRouter(r)
	checkRoleRouter(r, authMiddleware)
}

func noCheckRoleRouter(r *gin.Engine) {
	v1 := r.Group("/api/v1")
	for _, f := range routerNoCheckRole {
		f(v1)
	}
}

func checkRoleRouter(r *gin.Engine, authMiddleware *jwt.GinJWTMiddleware) {
	v1 := r.Group("/api/v1")
	for _, f := range routerCheckRole {
		f(v1, authMiddleware)
	}
}
