package dto

import (
	"go-admin/common/dto"
)

// AlertsGetPageReq 数据预警列表筛选：kind 按类型、status 按恢复状态、
// start/end 按 LastSeen（Unix 秒，含头不含尾）。
type AlertsGetPageReq struct {
	dto.Pagination `search:"-"`
	Kind           string `form:"kind"`   // used_quota_drop | quota_per_unit_drop；空 = 全部
	Status         string `form:"status"` // open | recovered；空 = 全部
	Start          int64  `form:"start"`  // LastSeen 起点（含）
	End            int64  `form:"end"`    // 终点（不含）
}

// AlertRow 是预警页的一行。渠道/站点名联表取（软删渠道仍能回溯，
// 名字空了由前端兜底显示 target id）。
type AlertRow struct {
	Id          int64   `json:"id"`
	Kind        string  `json:"kind"`
	Target      string  `json:"target"`
	TargetId    int64   `json:"target_id"`
	PoolId      int64   `json:"pool_id"`
	NewApiId    int     `json:"new_api_id"`
	ChannelName string  `json:"channel_name"` // 渠道预警：渠道推送名
	PoolName    string  `json:"pool_name"`    // 站点预警：站点名
	OldValue    float64 `json:"old_value"`
	NewValue    float64 `json:"new_value"`
	DropValue   float64 `json:"drop_value"`
	Count       int     `json:"count"`
	FirstSeen   int64   `json:"first_seen"`
	LastSeen    int64   `json:"last_seen"`
	Recovered   bool    `json:"recovered"`
	RecoveredAt int64   `json:"recovered_at"`
}
