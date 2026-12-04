package models

import (
	"go-admin/common/models"
)

// RateApply is a supplier's special-discount application for one TEMPLATE:
// once approved it prices every channel of the applicant that rides that
// template (the 渠道表对应多条特殊折扣记录 link runs through the template).
// Rows are append-only history — a channel resolves its effective rate from
// the LATEST approved row of its (owner, template) pair, falling back to the
// template's own rate; applying again never rewrites an old row.
type RateApply struct {
	models.Model
	TemplateId  int64   `gorm:"index"`              // 申请的模板
	OwnerUserId int     `gorm:"index"`              // 申请人（其名下挂该模板的渠道生效）
	Rate        float64 `gorm:"type:decimal(18,6)"` // 申请折扣（0,1000]
	Reason      string  `gorm:"size:200"`           // 申请说明（给审批人看）
	Status      int     ``                          // 1 待审批 / 2 已通过 / 3 已驳回 / 4 已作废
	ReviewedBy  int     ``                          // 审批人 sys_user.id；0 = 未审
	ReviewedAt  *int64  // 审批时间（Unix 秒）
	models.ControlBy
	models.ModelTime
}

// Rate-apply states.
const (
	RateApplyPending  = 1 // 待审批
	RateApplyApproved = 2 // 已通过
	RateApplyRejected = 3 // 已驳回
	RateApplyVoided   = 4 // 已作废（同模板新申请提交后自动作废旧的待审批记录）
)

func (*RateApply) TableName() string    { return "nasub_rate_apply" }
func (e *RateApply) GetId() interface{} { return e.Id }
