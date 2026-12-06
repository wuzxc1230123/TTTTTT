package models

import (
	"time"
)

// PortalProfile marks a sys_user as a supplier. Its existence is the one
// judgement the module makes (design doc A2/D2): settlements, ptl_ tokens and
// the workspace menus are for users that have this row; an account without it
// can still own channels it self-onboarded. Nothing else is stored here —
// the old log_scope field became the nasub:logs:scopeAll button permission,
// and ownership lives on sys_user.create_by.
//
// Level is the supplier family tier: a plain supplier, a master supplier
// (总供应商, may create sub-suppliers) or a sub-supplier (子供应商, settled
// via its master). The parent link is NOT stored here — the child's
// sys_user.create_by already is that link, the same column the ownership
// chain reads.
type PortalProfile struct {
	UserId    int       `gorm:"primaryKey"` // sys_user.id
	CreatedAt time.Time // when the account was made a supplier
	Level     int       `gorm:"default:1"` // 1 供应商 / 2 总供应商 / 3 子供应商
}

// Supplier tiers. Zero (a row written before the column existed and not
// backfilled) reads as a plain supplier wherever the tier matters.
const (
	LevelSupplier = 1 // 供应商：管理员创建，独立结算
	LevelMaster   = 2 // 总供应商：管理员创建，可发展子供应商，家族结算
	LevelSub      = 3 // 子供应商：总供应商创建，用量归结到其总供应商结算
)

func (*PortalProfile) TableName() string { return "nasub_portal_profile" }
