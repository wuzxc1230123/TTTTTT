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
type PortalProfile struct {
	UserId    int       `gorm:"primaryKey"` // sys_user.id
	CreatedAt time.Time // when the account was made a supplier
}

func (*PortalProfile) TableName() string { return "nasub_portal_profile" }
