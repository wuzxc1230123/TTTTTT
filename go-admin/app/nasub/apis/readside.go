package apis

import (
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service"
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
		e.Errors = err
		return
	}
	if err := s.List(c.Request.Context(), &req, &list, &count, &openCount); err != nil {
		e.Error(500, err, "查询数据预警失败")
		return
	}
	e.OK(gin.H{"list": list, "count": count, "pageIndex": req.GetPageIndex(),
		"pageSize": req.GetPageSize(), "openCount": openCount}, "ok")
}
