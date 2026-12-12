package apis

import (
	"github.com/gin-gonic/gin"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"

	"go-admin/app/nasub/service/board"
)

// Board 控制台本地统计（首页看板）：现查本地库——密钥数量（nasub_supply_key）
// 与本地已落库的请求日志用量（nasub_key_request_log，密钥日志 worker 抄回），
// 永不触碰站点。旧版逐站点同步的 worker 与缓存包已退场，响应不再有版本
// 信封——本地聚合足够便宜，每张页面按自己的节拍整包取。
type Board struct {
	api.Api
}

// Get
//
//	@Summary      控制台本地统计
//	@Description  本地数据看板：密钥数量（合计/启用/停用）与本地请求日志的
//	@Description  消耗统计——近 24 小时与保留期内累计的请求数/Token/消耗，
//	@Description  以及近 48 小时小时桶与近 29 天日历日桶的按模型序列。只读
//	@Description  本地表，永不触碰站点。
//	@Tags         nasub-board
//	@Security     Bearer
//	@Success      200  {object} response.Response
//	@Router       /api/v1/nasub/board [get]
func (e Board) Get(c *gin.Context) {
	if err := e.MakeContext(c).MakeOrm().Errors; err != nil {
		e.Error(500, err, "看板统计不可用")
		return
	}
	stats, err := board.Build(c.Request.Context(), e.Orm)
	if err != nil {
		e.Error(500, err, "看板统计查询失败")
		return
	}
	e.OK(stats, "ok")
}
