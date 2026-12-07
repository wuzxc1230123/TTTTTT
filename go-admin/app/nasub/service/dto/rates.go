package dto

// 特殊折扣申请（供应商按渠道分组申请，管理员审批）的出入参。

// RateApplyView 折扣申请的一行：admin 全量列表与 portal「我的申请」共用。
// EffectiveRate 是该 (申请人, 渠道分组) 当前的生效折扣（自己最新通过的申请 >
// 总代家族折扣 > 分组折扣 > 1，与账单 EffectiveRates 同一条规则）——admin 审批
// 列表参考现价，portal 列表展示用。
type RateApplyView struct {
	Id             int     `json:"id"`
	ChannelGroupId int     `json:"channelGroupId"`
	GroupName      string  `json:"groupName"`   // 分组名（申请时启用；后删组显示「已删分组」）
	ChannelType    int     `json:"channelType"` // 分组的渠道类型（展示标签用）
	OwnerUserId    int     `json:"ownerUserId"`
	Username       string  `json:"username"`
	NickName       string  `json:"nickName"`
	Rate           float64 `json:"rate"`
	EffectiveRate  float64 `json:"effectiveRate"`
	Reason         string  `json:"reason"`
	Status         int     `json:"status"` // 1 待审批 / 2 已通过 / 3 已驳回 / 4 已作废
	// Source 行的来路（models.RateSource*）：1 供应商申请 / 2 管理员直调。
	Source int `json:"source"`
	// ReviewNote 审批/作废备注：驳回理由、分组调价作废、管理员撤销。
	ReviewNote     string `json:"reviewNote,omitempty"`
	ReviewedByName string `json:"reviewedByName"`
	CreatedAt      int64  `json:"createdAt"`
	ReviewedAt     *int64 `json:"reviewedAt,omitempty"`
}

// RateAppliesGetPageReq 折扣申请列表搜索（admin 全量）：状态/分组/账号模糊。
type RateAppliesGetPageReq struct {
	Pagination     `search:"-"`
	Status         int    `form:"status"` // 0 = 全部
	ChannelGroupId int    `form:"group_id"`
	Username       string `form:"username"` // 申请人账号模糊
}

// OwnRateAppliesGetPageReq 我的申请搜索（portal，固定 owner = 调用者）。
type OwnRateAppliesGetPageReq struct {
	Pagination     `search:"-"`
	Status         int `form:"status"`
	ChannelGroupId int `form:"group_id"`
}

// RateTypesGetReq 启用分组折扣列表查询（portal）：行数 ≤ 启用分组数，无
// 筛选，仅保留分页参数（响应形状与旧列表一致，表格可直接用）。
type RateTypesGetReq struct {
	Pagination `search:"-"`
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

// RateApplyReviewReq 审批：action = approve | reject；note 为审批备注
// （驳回理由，落 review_note，申请人在「我的申请」里能看到）。
type RateApplyReviewReq struct {
	Action string `json:"action"`
	Note   string `json:"note"`
}

// ── 管理员按用户直调折扣（供应商管理页「折扣」弹窗） ──────────────

// UserRateGroupRow 折扣弹窗的一行：一个启用中的渠道分组在该用户身上的
// 折扣全景。RefRate 是分组折扣（渠道分组页配置）；Rate 是当前实际计价的
// 生效折扣，Source 标明它的来路——0 按分组价 / 1 供应商申请 / 2 管理员
// 设定 / 3 总代家族（自己没有申请时吃 create_by 的通过申请）。Source=3
// 时「恢复分组价」动不了这条折扣（作废自己的记录不改变家族来源），前端
// 据此置灰并提示去总代处操作。Pending/PendingRate 是该用户自己待审批申
// 请的标记与折扣（通过前账单仍按 Rate 走）。ApplyReason/ApplyAt 是最新
// 通过行（自己名下）的说明与时间，给操作者留个上下文。
type UserRateGroupRow struct {
	GroupId     int     `json:"groupId"`
	GroupName   string  `json:"groupName"`
	ChannelType int     `json:"channelType"`
	RefRate     float64 `json:"refRate"`
	Rate        float64 `json:"rate"`
	Source      int     `json:"source"` // 0 分组价 / 1 供应商申请 / 2 管理员设定 / 3 总代家族
	Pending     bool    `json:"pending"`
	PendingRate float64 `json:"pendingRate,omitempty"`
	ApplyReason string  `json:"applyReason,omitempty"`
	ApplyAt     int64   `json:"applyAt,omitempty"` // 最新通过行的创建时间（Unix 秒；0 = 无）
}

// UserRateSetReq 设定用户折扣：对启用分组写一条管理员已通过记录（0 < rate
// <= 1000）；note 是操作备注，存进记录的 Reason（列表与审计可见）。
type UserRateSetReq struct {
	GroupId int     `json:"groupId"`
	Rate    float64 `json:"rate"`
	Note    string  `json:"note"`
}

// UserRatesGetPageReq 折扣弹窗查询（admin）：行集 = 启用分组全集，行数
// 少但仍走分页信封与列表页同构；group_id 收窄到单个启用分组（0 = 全部）。
type UserRatesGetPageReq struct {
	Pagination `search:"-"`
	GroupId    int `form:"group_id"`
}

// UserIdReq 折扣直调路由的目标用户（URI :id）。
type UserIdReq struct {
	Id int `uri:"id"`
}
