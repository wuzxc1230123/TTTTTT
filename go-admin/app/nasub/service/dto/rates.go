package dto

import "go-admin/common/dto"

// 特殊折扣申请（供应商按渠道分组申请，管理员审批）的出入参。

// RateApplyView 折扣申请的一行：admin 全量列表与 portal「我的申请」共用。
// EffectiveRate 是该 (申请人, 渠道分组) 当前的生效折扣（自己最新通过的申请 >
// 总代家族折扣 > 分组折扣 > 1，与账单 EffectiveRates 同一条规则）——admin 审批
// 列表参考现价，portal 列表展示用。
type RateApplyView struct {
	Id               int     `json:"id"`
	ChannelGroupId   int     `json:"channelGroupId"`
	GroupName        string  `json:"groupName"`   // 分组名（申请时启用；后删组显示「已删分组」）
	ChannelType      int     `json:"channelType"` // 分组的渠道类型（展示标签用）
	OwnerUserId      int     `json:"ownerUserId"`
	Username         string  `json:"username"`
	NickName         string  `json:"nickName"`
	Rate             float64 `json:"rate"`
	EffectiveRate    float64 `json:"effectiveRate"`
	Reason           string  `json:"reason"`
	Status           int     `json:"status"` // 1 待审批 / 2 已通过 / 3 已驳回 / 4 已作废
	ReviewedByName   string  `json:"reviewedByName"`
	CreatedAt        int64   `json:"createdAt"`
	ReviewedAt       *int64  `json:"reviewedAt,omitempty"`
}

// RateAppliesGetPageReq 折扣申请列表搜索（admin 全量）：状态/分组/账号模糊。
type RateAppliesGetPageReq struct {
	dto.Pagination `search:"-"`
	Status         int    `form:"status"` // 0 = 全部
	ChannelGroupId int    `form:"group_id"`
	Username       string `form:"username"` // 申请人账号模糊
}

// OwnRateAppliesGetPageReq 我的申请搜索（portal，固定 owner = 调用者）。
type OwnRateAppliesGetPageReq struct {
	dto.Pagination `search:"-"`
	Status         int `form:"status"`
	ChannelGroupId int `form:"group_id"`
}

// RateTypesGetReq 启用分组折扣列表查询（portal）：行数 ≤ 启用分组数，无
// 筛选，仅保留分页参数（响应形状与旧列表一致，表格可直接用）。
type RateTypesGetReq struct {
	dto.Pagination `search:"-"`
}

// RateApplyGroupRow 工作台折扣信息的一行：一个启用中的渠道分组（行集 =
// 启用分组全集，与名下渠道无关）。Rate 是当前实际计价的生效折扣（自己的
// 最新通过申请 > 总代家族折扣 > 分组折扣，与账单 EffectiveRates 同一条规
// 则）；没有特殊折扣时它等于 RefRate，页面据此显示「按分组折扣计费」。
// Pending 标记该分组还有待审批的申请——通过前账单仍按 Rate 走，PendingRate
// 是那条待审批申请的折扣（最新一条），页面把它亮在待审批标记旁，避免和
// 生效折扣混淆。只列启用中的分组（停用组视同未分组，折扣面价 1，无处可申请）。
type RateApplyGroupRow struct {
	GroupId     int     `json:"groupId"`
	GroupName   string  `json:"groupName"`
	ChannelType int     `json:"channelType"` // 分组的渠道类型（展示标签用）
	RefRate     float64 `json:"refRate"`     // 分组折扣（渠道分组页配置）
	Rate        float64 `json:"rate"`        // 当前生效折扣
	Pending     bool    `json:"pending"`     // 该分组有待审批的申请
	PendingRate float64 `json:"pendingRate"` // 待审批申请的折扣（最新一条；Pending 时有效）
}

// RateApplyCreateReq 发起申请：对一个启用中的渠道分组申请折扣（0 < rate <= 1000）。
type RateApplyCreateReq struct {
	ChannelGroupId int     `json:"channelGroupId"`
	Rate           float64 `json:"rate"`
	Reason         string  `json:"reason"`
}

// RateApplyReviewReq 审批：action = approve | reject。
type RateApplyReviewReq struct {
	Action string `json:"action"`
}
