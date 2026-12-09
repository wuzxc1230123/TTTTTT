package apis

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service/board"
)

// Board 平台数据看板（控制台页）：读 worker 写好的缓存包，永不碰站点。
type Board struct {
	api.Api
}

// Get
//
//	@Summary      平台数据看板（缓存数据包）
//	@Description  worker 定时从各站点汇总的看板数据包：平台与各站点的 24h
//	@Description  指标与按小时×模型的消耗分布。只读缓存，永不触碰站点——
//	@Description  version 与缓存 generated_at（内容版本，只在数据变化时移动）
//	@Description  相同时只回 unchanged，不带载荷；worker_stale 按缓存行的
//	@Description  心跳判断写入侧是否存活（服务端时钟，不受客户端时差影响）
//	@Tags         nasub-board
//	@Param        version  query int     false "调用方持有的 generated_at；相同则回 {unchanged:true}"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/board [get]
func (e Board) Get(c *gin.Context) {
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Error(500, err, "看板缓存不可用")
		return
	}
	pkg, beat, ok := board.Load(c.Request.Context(), e.Orm)
	if !ok {
		// 尚无任何同步轮次（新库/新功能）：空包让页面走空态，而不是报错。
		e.OK(gin.H{"generated_at": 0, "unchanged": false, "worker_stale": false,
			"scoped": false, "scope": "", "package": nil}, "ok")
		return
	}
	// The version moves only with the content now, so the heartbeat the
	// writer touches every round — loaded above as the row's updated_at — is
	// what separates a quiet-but-alive writer from a dead one. Five intervals
	// of slack covers a slow round and a restart.
	stale := time.Since(beat) > 5*board.RoundEvery
	reply := gin.H{"generated_at": pkg.GeneratedAt, "worker_stale": stale,
		"scoped": false, "scope": ""}
	if board.Settled(c.Query("version"), pkg) {
		reply["unchanged"], reply["package"] = true, nil
	} else {
		reply["unchanged"], reply["package"] = false, pkg
	}
	e.OK(reply, "ok")
}
