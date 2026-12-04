package dto

import "go-admin/common/dto"

// 特殊折扣申请（供应商按模板申请，管理员审批）的出入参。

// RateApplyView 折扣申请的一行：admin 全量列表与 portal「我的申请」共用。
// EffectiveRate 是该 (申请人, 模板) 当前的生效折扣（最新通过的申请 > 模板
// 价 > 1），portal 列表展示用；admin 列表也带（审批时参考现价）。
type RateApplyView struct {
	Id               int     `json:"id"`
	TemplateId       int64   `json:"templateId"`
	TemplateName     string  `json:"templateName"`
	OwnerUserId      int     `json:"ownerUserId"`
	Username         string  `json:"username"`
	NickName         string  `json:"nickName"`
	Rate             float64 `json:"rate"`
	EffectiveRate    float64 `json:"effectiveRate"`
	AffectedChannels int64   `json:"affectedChannels"` // 申请人名下挂该模板的渠道数（含软删）
	Reason           string  `json:"reason"`
	Status           int     `json:"status"` // 1 待审批 / 2 已通过 / 3 已驳回 / 4 已作废
	ReviewedByName   string  `json:"reviewedByName"`
	CreatedAt        int64   `json:"createdAt"`
	ReviewedAt       *int64  `json:"reviewedAt,omitempty"`
}

// RateAppliesGetPageReq 折扣申请列表搜索（admin 全量）：状态/账号模糊。
type RateAppliesGetPageReq struct {
	dto.Pagination `search:"-"`
	Status         int    `form:"status"`    // 0 = 全部
	Username       string `form:"username"`  // 申请人账号模糊
	TemplateId     int64  `form:"template_id"`
}

// OwnRateAppliesGetPageReq 我的申请搜索（portal，固定 owner = 调用者）。
type OwnRateAppliesGetPageReq struct {
	dto.Pagination `search:"-"`
	Status         int    `form:"status"`
	TemplateName   string `form:"template_name"` // 模板名模糊（经模板表）
	PoolId         int64  `form:"pool_id"`       // 模板所在站点
}

// RateTemplatesGetReq 启用渠道模板折扣列表查询（portal，服务端分页）：
// 模板名模糊/站点筛选。
type RateTemplatesGetReq struct {
	dto.Pagination `search:"-"`
	TemplateName   string `form:"template_name"`
	PoolId         int64  `form:"pool_id"`
}

// RateApplyTemplateRow 工作台折扣信息的一行：名下启用中渠道所挂的一个模板。
// Rate 是当前实际计价的生效折扣（自己的最新通过申请 > 总代家族折扣 > 参考
// 折扣 > 1，与账单 EffectiveRates 同一条规则）；没有特殊折扣时它等于
// RefRate，页面据此显示「按参考折扣计费」。Pending 标记该模板还有待审批
// 的申请——通过前账单仍按 Rate 走。
type RateApplyTemplateRow struct {
	TemplateId   int64   `json:"templateId"`
	TemplateName string  `json:"templateName"`
	PoolId       int64   `json:"poolId"`
	PoolName     string  `json:"poolName"`
	RefRate      float64 `json:"refRate"`  // 模板参考折扣（settle_rate）
	Rate         float64 `json:"rate"`     // 当前生效折扣
	Channels     int64   `json:"channels"` // 启用中、挂该模板的名下渠道数
	Pending      bool    `json:"pending"`  // 该模板有待审批的申请
}

// RateApplyCreateReq 发起申请：对模板申请折扣（0 < rate <= 1000）。
type RateApplyCreateReq struct {
	TemplateId int64   `json:"templateId"`
	Rate       float64 `json:"rate"`
	Reason     string  `json:"reason"`
}

// RateApplyReviewReq 审批：action = approve | reject。
type RateApplyReviewReq struct {
	Action string `json:"action"`
}
