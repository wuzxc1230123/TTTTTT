package dto

import (
	"go-admin/common/dto"
)

// ChannelsGetPageReq 渠道列表搜索（服务端分页，活动渠道一页）。
type ChannelsGetPageReq struct {
	dto.Pagination `search:"-"`
	Name           string `form:"name"`        // 推送名模糊匹配（标识是其前缀，故按标识搜也命中）
	PoolID         int64  `form:"pool_id"`     // 投放所在站点
	TemplateID     int64  `form:"template_id"` // 上号所用模板
	Type           int    `form:"type"`        // 渠道类型（经模板过滤；工作台按类型筛）
	Status         int    `form:"status"`      // 1 启用 / 2 停用
	OwnerSelf      string `form:"owner"`       // "self"：仅管理员自上的号
	OwnerName      string `form:"owner_name"`  // 归属用户名模糊匹配（管理员）
	UserID         int64  `form:"user_id"`     // 归属供应商（管理员）
	Self           bool   `form:"self"`        // 工作台口径：只看自己名下的渠道（任何角色）
}

// ChannelLogsGetReq 渠道请求日志（实时账单页）查询：窗口为 Unix 秒
// （end 0 = 现在；服务层钳制 ≤24h 跨度、≤7 天回溯），pool_id 0 = 主投放。
type ChannelLogsGetReq struct {
	dto.Pagination `search:"-"`
	PoolID         int64  `form:"pool_id"`
	Start          int64  `form:"start"`
	End            int64  `form:"end"`
	ModelName      string `form:"model_name"`
}
