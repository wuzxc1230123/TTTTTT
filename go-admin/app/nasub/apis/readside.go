package apis

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/board"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

type ReadSide struct {
	api.Api
}

// AllSettlements
//
//	@Summary      结账日志（跨供应商，分页）
//	@Description  data_scope=1 见全部；否则仅自己创建账号的流水；供应商为
//	@Description  家族流水（本人+名下子供应商），登记人不下发。账号/昵称模糊 + 时间范围
//	@Tags         nasub-settlements
//	@Param        username   query string  false  "账号模糊匹配"
//	@Param        nick_name  query string  false  "昵称模糊匹配"
//	@Param        start      query int     false  "起始 Unix 秒（含）"
//	@Param        end        query int     false  "截止 Unix 秒（不含）"
//	@Param        pageIndex  query int     false  "页码，从 1 起"
//	@Param        pageSize   query int     false  "每页条数"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router       /api/v1/nasub/settlements/all [get]
func (e ReadSide) AllSettlements(c *gin.Context) {
	s := service.Suppliers{}
	req := dto.SettlementsAllGetPageReq{}
	list := make([]dto.SettlementAllRow, 0)
	var count int64
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	sumUsd, err := s.ListAllSettlements(c.Request.Context(), nasubCaller(c), req, &list, &count)
	if err != nil {
		e.Error(500, err, "获取结账日志失败")
		return
	}
	// sumUsd 为窗口净额合计（全部筛选行，含冲销）：对账页合计条
	e.OK(gin.H{"list": list, "count": count, "pageIndex": req.GetPageIndex(),
		"pageSize": req.GetPageSize(), "sumUsd": sumUsd}, "ok")
}

// Board
//
//	@Summary      平台数据看板（缓存数据包）
//	@Description  worker 定时从各站点汇总的看板数据包：平台与各站点的 24h
//	@Description  指标与按小时×模型的消耗分布。只读缓存，永不触碰站点——
//	@Description  version 与缓存 generated_at（内容版本，只在数据变化时移动）
//	@Description  相同时只回 unchanged，不带载荷；worker_stale 按缓存行的
//	@Description  心跳判断写入侧是否存活（服务端时钟，不受客户端时差影响）
//	@Description  供应商（nasub_portal*）只得到自己渠道所在的站点，合计也只算这些站点：
//	@Description  scoped=true，scope 是这份站点清单的戳，随 version 一起回传才算「未变」
//	@Tags         nasub-board
//	@Param        version  query int     false "调用方持有的 generated_at；相同则回 {unchanged:true}"
//	@Param        scope    query string  false "调用方持有的 scope（供应商视图）；与 version 同时相同才回 unchanged"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/board [get]
func (e ReadSide) Board(c *gin.Context) {
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Error(500, err, "看板缓存不可用")
		return
	}
	pkg, beat, ok := board.Load(c.Request.Context(), e.Orm)
	// A supplier reads the sites their own channels sit on, and totals over
	// those alone (方案决策点 D2): the platform's site list and its totals
	// are not theirs. Admins get the package as the worker wrote it.
	cl := nasubCaller(c)
	if !ok {
		// 尚无任何同步轮次（新库/新功能）：空包让页面走空态，而不是报错。
		e.OK(gin.H{"generated_at": 0, "unchanged": false, "worker_stale": false, "package": nil,
			"scoped": cl.Supplier, "scope": ""}, "ok")
		return
	}
	scope := ""
	if cl.Supplier {
		allowed, serr := channels.SupplierSites(c.Request.Context(), e.Orm, cl)
		if serr != nil {
			e.Error(500, serr, "看板缓存不可用")
			return
		}
		pkg = board.View(pkg, allowed)
		scope = board.ScopeStamp(allowed)
	}
	// The version moves only with the content now, so the heartbeat the
	// writer touches every round — loaded above as the row's updated_at — is
	// what separates a quiet-but-alive writer from a dead one. Five intervals
	// of slack covers a slow round and a restart.
	stale := time.Since(beat) > 5*runtime.Tune().BoardEvery
	reply := gin.H{"generated_at": pkg.GeneratedAt, "worker_stale": stale, "scoped": cl.Supplier, "scope": scope}
	if board.Settled(c.Query("version"), c.Query("scope"), pkg, scope) {
		reply["unchanged"], reply["package"] = true, nil
	} else {
		reply["unchanged"], reply["package"] = false, pkg
	}
	e.OK(reply, "ok")
}
