package apis

import (
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service"
	"go-admin/app/nasub/service/board"
	"go-admin/app/nasub/service/dto"
)

type ReadSide struct {
	api.Api
}

// OwnSettlements
//
//	@Summary      我的结账（供应商自见）
//	@Tags         nasub-settlements
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/settlements [get]
func (e ReadSide) OwnSettlements(c *gin.Context) {
	s := service.Settlements{}
	var out dto.OwnSettlements
	if err := e.MakeContext(c).MakeOrm().MakeService(&s.Service).Errors; err != nil {
		e.Errors = err
		return
	}
	if err := s.Own(c.Request.Context(), nasubCaller(c), &out); err != nil {
		e.Error(500, err, "查询结账汇总失败")
		return
	}
	e.OK(out, "ok")
}

// AllSettlements
//
//	@Summary      结账日志（跨供应商，分页）
//	@Description  data_scope=1 见全部；否则仅自己创建账号的流水。账号/昵称模糊 + 时间范围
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

// DataAlerts
//
//	@Summary      数据预警（金额回落记录）
//	@Description  定期同步发现的金额回落：渠道消耗或站点额度单位比上次同步变少，
//	@Description  恢复后自动标记。openCount 是当前筛选下未恢复的条数
//	@Tags         nasub-alerts
//	@Param        kind    query string false "used_quota_drop | quota_per_unit_drop"
//	@Param        status  query string false "open | recovered"
//	@Param        start   query int    false "LastSeen 起点 Unix 秒（含）"
//	@Param        end     query int    false "终点 Unix 秒（不含）"
//	@Param        pageIndex query int  false "页码，从 1 起"
//	@Param        pageSize  query int  false "每页条数"
//	@Security    Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/alerts [get]
func (e ReadSide) DataAlerts(c *gin.Context) {
	s := service.Alerts{}
	req := dto.AlertsGetPageReq{}
	list := make([]dto.AlertRow, 0)
	var count, openCount int64
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).MakeService(&s.Service).Errors; err != nil {
		e.Error(500, err, "查询数据预警失败")
		return
	}
	if err := s.List(c.Request.Context(), &req, &list, &count, &openCount); err != nil {
		e.Error(500, err, "查询数据预警失败")
		return
	}
	e.OK(gin.H{"list": list, "count": count, "pageIndex": req.GetPageIndex(),
		"pageSize": req.GetPageSize(), "openCount": openCount}, "ok")
}

// Board
//
//	@Summary      平台数据看板（缓存数据包）
//	@Description  worker 定时从各站点汇总的看板数据包：平台与各站点的 24h
//	@Description  指标与按小时×模型的消耗分布。只读缓存，永不触碰站点——
//	@Description  version 与缓存 generated_at（内容版本，只在数据变化时移动）
//	@Description  相同时只回 unchanged，不带载荷；worker_stale 按缓存行的
//	@Description  心跳判断写入侧是否存活（服务端时钟，不受客户端时差影响）
//	@Tags         nasub-board
//	@Param        version  query int  false "调用方持有的 generated_at；相同则回 {unchanged:true}"
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/board [get]
func (e ReadSide) Board(c *gin.Context) {
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Error(500, err, "看板缓存不可用")
		return
	}
	pkg, beat, ok := board.Load(c.Request.Context(), e.Orm)
	if !ok {
		// 尚无任何同步轮次（新库/新功能）：空包让页面走空态，而不是报错。
		e.OK(gin.H{"generated_at": 0, "unchanged": false, "worker_stale": false, "package": nil}, "ok")
		return
	}
	// The version moves only with the content now, so the heartbeat the
	// writer touches every round — loaded above as the row's updated_at — is
	// what separates a quiet-but-alive writer from a dead one. Five intervals
	// of slack covers a slow round and a restart.
	stale := time.Since(beat) > 5*runtime.Tune().BoardEvery
	if v, err := strconv.ParseInt(c.Query("version"), 10, 64); err == nil && v == pkg.GeneratedAt {
		e.OK(gin.H{"generated_at": pkg.GeneratedAt, "unchanged": true, "worker_stale": stale, "package": nil}, "ok")
		return
	}
	e.OK(gin.H{"generated_at": pkg.GeneratedAt, "unchanged": false, "worker_stale": stale, "package": pkg}, "ok")
}
