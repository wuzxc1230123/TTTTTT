package apis

import (
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

// Anomalies 同步异常台账（供货管理 · 后台专用）：同步轮检测出的「不能对」
// 的问题清单——消耗变少（quota_drop）、站点模型超出配置（models_mismatch）、
// 远端已删（remote_deleted）。一行 = 一个问题实例（指纹去重，复现只涨次数），
// 行上是发现时刻的快照（批次/渠道/分组/站点/归属人）加类别。只读：台账由
// worker 的同步轮写入，页面不提供裁决动作。
type Anomalies struct {
	api.Api
}

// List
//
//	@Summary      同步异常台账（分页）
//	@Description  调用者可见集内的同步异常：时间（首次发现/最近复现）、类别、批次、渠道、分组、站点、归属人、异常类型与次数；按最近复现倒序
//	@Tags         nasub-anomalies
//	@Param        kind         query  string  false  "异常类型：quota_drop（消耗变少）/ models_mismatch（模型超出配置）/ remote_deleted（远端已删）；空 = 全部"
//	@Param        category     query  string  false  "类别：billing（账务）/ config（配置）/ lifecycle（生命周期）；空 = 全部"
//	@Param        start_time   query  int     false  "最近复现起点（unix 秒，含）"
//	@Param        end_time     query  int     false  "最近复现终点（unix 秒，含）"
//	@Param        supply_label query  string  false  "批次名称模糊匹配"
//	@Param        channel_name query  string  false  "渠道名称模糊匹配"
//	@Param        user_id      query  int     false  "按归属供应商过滤（管理员任意，总代含名下家族）"
//	@Param        pageIndex    query  int     false  "页码，从 1 起"
//	@Param        pageSize     query  int     false  "每页条数"
//	@Security    Bearer
//	@Success     200  {object} response.Response
//	@Router       /api/v1/nasub/channel-anomalies [get]
func (e Anomalies) List(c *gin.Context) {
	req := dto.AnomaliesGetPageReq{}
	if err := e.MakeContext(c).MakeOrm().Bind(&req, binding.Query).Errors; err != nil {
		e.Errors = err
		return
	}
	if req.UserID < 0 {
		e.Error(400, nil, "无效的 user_id")
		return
	}
	list, count, err := channels.Service{}.ListAnomalies(c.Request.Context(), nasubCaller(c), channels.AnomaliesQuery{
		Kind: req.Kind, Category: req.Category, StartTime: req.StartTime, EndTime: req.EndTime,
		SupplyLabel: req.SupplyLabel, ChannelName: req.ChannelName, UserID: req.UserID,
		PageIndex: req.GetPageIndex(), PageSize: req.GetPageSize(),
	})
	if err != nil {
		clientErr(&e.Api, err, "获取同步异常失败")
		return
	}
	e.OK(gin.H{"list": list, "count": count, "pageIndex": req.GetPageIndex(),
		"pageSize": req.GetPageSize()}, "ok")
}
