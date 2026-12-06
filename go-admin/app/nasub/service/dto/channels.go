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
	UserID         int64  `form:"user_id"`     // 归属供应商（管理员任意，总代含名下家族）
	Self           bool   `form:"self"`        // 工作台口径：只看自己名下的渠道（任何角色）
	SupplyID       int64  `form:"supply_id"`   // 上传主表行：批次明细弹窗按它取子表渠道
}

// SuppliesGetPageReq 上传主表（批次）列表搜索：一行 = 一次上号提交及其
// 子表渠道的金额汇总（已用/已结/待结），管理端「上号」页的主表视图。
type SuppliesGetPageReq struct {
	dto.Pagination `search:"-"`
	Label          string `form:"label"`   // 标识模糊匹配（一次提交的批次标识）
	Type           int    `form:"type"`    // 渠道分类（提交时的类型号）
	Status         int    `form:"status"`  // 批次意向状态：1 启用 / 2 停用；0/缺省 = 不限
	UserID         int64  `form:"user_id"` // 归属供应商（管理员任意，总代含名下家族）
	Lost           bool   `form:"lost"`    // 只看「失联批次」：存在主表/子表/远端状态未收敛的渠道
}

// AnomaliesGetPageReq 同步异常台账搜索：一行 = 一个问题实例（指纹去重），
// 供货管理「同步异常」页的主视图。
type AnomaliesGetPageReq struct {
	dto.Pagination `search:"-"`
	Kind           string `form:"kind"`    // 异常类型：quota_drop / models_mismatch；空 = 全部
	PoolID         int64  `form:"pool_id"` // 发现时所在站点
	Label          string `form:"label"`   // 批次标识模糊匹配
	UserID         int64  `form:"user_id"` // 归属供应商（管理员任意，总代含名下家族）
}
