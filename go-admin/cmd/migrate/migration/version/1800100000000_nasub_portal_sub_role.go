package version

import (
	"errors"
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 子供应商专用角色 nasub_portal_sub：工作台只留 添加供货(9610/9611)、
// 我的渠道(9601)、实时账单(9612) 三页——看不到结账记录(9605)、操作记录
// (9607)、折扣申请(9613/9614) 与子供应商管理(9620)。四件事：
//  1. 建角色（存在即沿用）；
//  2. 菜单从 nasub_portal 复制后裁掉工作台高阶四页（动态复制对历史菜单
//     免疫；子供应商仍持 9600 目录与上号按钮位）；
//  3. casbin 同样复制 portal 全量策略再裁掉裁掉页对应的接口
//     （结账记录/操作记录/折扣申请三条 GET + 折扣申请 POST）；
//  4. 存量子供应商降级：level=3 且仍穿 nasub_portal 的账号批量换到新角色
//     （此前子供应商与普通供应商同一角色，看到的是完整工作台）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1800100000000NasubPortalSubRole)
}

const roleNasubPortalSub = "nasub_portal_sub" // 子供应商

func _1800100000000NasubPortalSubRole(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 1) 角色
		var role adminmodels.SysRole
		err := tx.Where("role_key = ?", roleNasubPortalSub).First(&role).Error
		if err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			role = adminmodels.SysRole{RoleName: "子供应商", RoleKey: roleNasubPortalSub,
				DataScope: "5", Status: "2", RoleSort: 5,
				Remark: "nasub 初始模板：子供应商（仅添加供货/我的渠道/实时账单）"}
			if err := tx.Create(&role).Error; err != nil {
				return err
			}
		}

		// 2) 菜单：复制 portal 全量 → 裁掉四页
		if err := tx.Exec(
			"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, menu_id FROM sys_role_menu rm "+
				"JOIN sys_role r ON r.role_id = rm.role_id WHERE r.role_key = ? "+
				"AND NOT EXISTS (SELECT 1 FROM sys_role_menu rm2 WHERE rm2.role_id = ? AND rm2.menu_id = rm.menu_id)",
			role.RoleId, roleNasubPortal, role.RoleId).Error; err != nil {
			return err
		}
		if err := tx.Exec(
			"DELETE FROM sys_role_menu WHERE role_id = ? AND menu_id IN (9605, 9607, 9613, 9614)",
			role.RoleId).Error; err != nil {
			return err
		}

		// 3) casbin：复制 portal 全量 → 裁掉被裁页面对应的接口
		if err := tx.Exec(
			"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) "+
				"SELECT 'p', ?, v1, v2, v3, v4, v5 FROM casbin_rule "+
				"WHERE ptype = 'p' AND v0 = ? "+
				"AND NOT EXISTS (SELECT 1 FROM casbin_rule c2 WHERE c2.ptype = 'p' AND c2.v0 = ? AND c2.v1 = casbin_rule.v1 AND c2.v2 = casbin_rule.v2)",
			roleNasubPortalSub, roleNasubPortal, roleNasubPortalSub).Error; err != nil {
			return err
		}
		for _, k := range []struct{ path, method string }{
			{"/api/v1/nasub/settlements", "GET"},         // 结账记录
			{"/api/v1/nasub/auditlogs", "GET"},           // 操作记录
			{"/api/v1/nasub/portal/rate-applies", "GET"}, // 折扣申请
			{"/api/v1/nasub/portal/rate-applies", "POST"},
		} {
			if err := tx.Exec(
				"DELETE FROM casbin_rule WHERE ptype = 'p' AND v0 = ? AND v1 = ? AND v2 = ?",
				roleNasubPortalSub, k.path, k.method).Error; err != nil {
				return err
			}
		}

		// 4) 存量降级：level=3 且仍是 nasub_portal 的账号换到子供应商角色
		if err := tx.Exec(
			"UPDATE sys_user SET role_id = ? WHERE role_id = (SELECT role_id FROM sys_role WHERE role_key = ?) "+
				"AND user_id IN (SELECT p.user_id FROM nasub_portal_profile p WHERE p.level = 3)",
			role.RoleId, roleNasubPortal).Error; err != nil {
			return err
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
