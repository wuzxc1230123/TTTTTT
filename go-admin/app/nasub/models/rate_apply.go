package models

import (
	"go-admin/common/models"
)

// RateApply is a supplier's special-discount application for one CHANNEL
// GROUP（折扣与「渠道分组」挂钩：模板绑分组即选口径，见 ChannelGroup）：
// once approved it prices every channel of the applicant whose template is
// bound to that group (the 渠道表对应多条特殊折扣记录 link runs through each
// channel's template's group_id). Rows are append-only history — a channel
// resolves its effective rate from the LATEST approved row of its (owner,
// channel group) pair, falling back to the group's settle rate; applying
// again never rewrites an old row.
type RateApply struct {
	models.Model
	// ChannelGroupId 是申请的渠道分组（nasub_channel_group.id）。只接受
	// 启用中的分组；分组停用后申请视同不存在（折扣随分组停用回面价 1）。
	ChannelGroupId int     `gorm:"index"`              // 申请的渠道分组
	OwnerUserId    int     `gorm:"index"`              // 申请人（其名下绑定该分组的渠道生效）
	Rate           float64 `gorm:"type:decimal(18,6)"` // 申请折扣（0,1000]
	Reason         string  `gorm:"size:200"`           // 申请说明（给审批人看）
	Status         int     ``                          // 1 待审批 / 2 已通过 / 3 已驳回 / 4 已作废
	ReviewedBy     int     ``                          // 审批人 sys_user.id；0 = 未审
	ReviewedAt     *int64  // 审批时间（Unix 秒）
	models.ControlBy
	models.ModelTime
}

// Rate-apply states.
const (
	RateApplyPending  = 1 // 待审批
	RateApplyApproved = 2 // 已通过
	RateApplyRejected = 3 // 已驳回
	RateApplyVoided   = 4 // 已作废（同分组新申请提交后自动作废旧的待审批记录）
)

func (*RateApply) TableName() string    { return "nasub_rate_apply" }
func (e *RateApply) GetId() interface{} { return e.Id }
