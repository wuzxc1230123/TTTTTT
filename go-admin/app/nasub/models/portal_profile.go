package models

import (
	"time"
)

// PortalProfile marks a sys_user as a supplier. Its existence is the one
// judgement the module makes (design doc A2/D2): settlements, ptl_ tokens and
// the workspace menus are for users that have this row; an ADMIN account
// without it can still own channels it self-onboarded (平台自己的号，不出账).
// A workspace-role account without it is the half-removed state UnmakeSupplier
// used to leave behind, and it is refused the shared channel routes. Nothing
// else is stored here — the old log_scope field became the nasub:logs:scopeAll
// button permission, and ownership lives on sys_user.create_by.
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

// The workspace roles (sys_role.role_key), one per tier. 角色是配置、档案才
// 是事实：工作台角色与供应商档案成对出现——取消供应商身份时角色一并摘掉
//（Suppliers.UnmakeSupplier），穿着工作台角色却没有档案的账号不进共用的
// 渠道路由（middleware.WorkbenchGuard）。
const (
	RoleKeyPortal       = "nasub_portal"
	RoleKeyPortalMaster = "nasub_portal_master"
	RoleKeyPortalSub    = "nasub_portal_sub"
)

// WorkbenchRoleKeys lists the three workspace roles, for IN clauses.
func WorkbenchRoleKeys() []string {
	return []string{RoleKeyPortal, RoleKeyPortalMaster, RoleKeyPortalSub}
}

// IsWorkbenchRole reports whether a role_key is one of the workspace roles.
func IsWorkbenchRole(roleKey string) bool {
	return roleKey == RoleKeyPortal || roleKey == RoleKeyPortalMaster || roleKey == RoleKeyPortalSub
}

func (*PortalProfile) TableName() string { return "nasub_portal_profile" }
