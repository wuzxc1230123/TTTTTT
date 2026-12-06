package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 角色定版：只留四个角色——系统管理员（admin）、供应商（nasub_portal）、
// 总供应商（nasub_portal_master）、子供应商（nasub_portal_sub）。四件事：
//  1. admin 菜单终版固化：全部 M/C 菜单、仍排除供应商工作台 9600 子树
//     （1800700000000/1801300000000 同一谓词）——「上号管理员」模板持有的
//     后台页面授权（站点/请求日志等）由这一步整体接管；admin 账号在
//     AuthCheckRole 里豁免 Enforce，无需任何 casbin 行；
//  2. 总供应商改名：「供应商总代」→「总供应商」（role_key 不变，业务代码
//     只引用 role_key）；
//  3. 工作台三角色排序归拢为 2/3/4（admin 恒为 1）；
//  4. 下线 nasub_super / nasub_admin 两个「上号管理员」模板：删
//     sys_user.role_id 绑定（置 0，等待重新分配角色）、残留的
//     sys_user_role 行（老库基础框架遗留，新链无此表）、sys_role_menu
//     授权、casbin 策略，最后删 sys_role 行本身（硬删，角色管理页与
//     登录侧都不再有）。
//
// 幂等：改名/排序按 role_key 命中，删除先按 role_key 解析出 id、角色不
// 存在时整段跳过。全新空库的种子已不再创建这两个角色，本迁移在其上是
// 纯空跑。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1805000000000NasubRoleCleanup)
}

// 下线的两个「上号管理员」模板（包内已有工作台三角色的 role_key 常量）
const (
	roleOffSuper = "nasub_super" // 上号管理员·全部数据
	roleOffAdmin = "nasub_admin" // 上号管理员·仅名下
)

func _1805000000000NasubRoleCleanup(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 1) admin 菜单终版固化（1800700000000 谓词：M/C 全量，除 9600 及
		//    其子树；paths 为 NULL 视为不在工作台子树内）
		var adminRole adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&adminRole).Error; err != nil {
			// 基础种子必然建 admin 角色；缺角色说明库未初始化，留给基础迁移
			return err
		}
		if err := tx.Exec(
			"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, menu_id FROM sys_menu "+
				"WHERE menu_type IN ('M','C') AND menu_id != 9600 "+
				"AND (paths IS NULL OR paths NOT LIKE '/0/9600/%') "+
				"AND NOT EXISTS (SELECT 1 FROM sys_role_menu rm WHERE rm.role_id = ? AND rm.menu_id = sys_menu.menu_id)",
			adminRole.RoleId, adminRole.RoleId).Error; err != nil {
			return err
		}

		// 2) 总供应商改名 + 3) 排序归拢（role_key 不变，业务代码只认 role_key）
		roles := []struct {
			key, name, remark string
			sort              int
		}{
			{roleNasubPortal, "供应商", "nasub 初始模板：供应商工作台", 2},
			{roleNasubPortalMaster, "总供应商", "nasub 初始模板：总供应商（可发展子供应商，家族归结结算）", 3},
			{roleNasubPortalSub, "子供应商", "nasub 初始模板：子供应商（仅添加供货/我的渠道）", 4},
		}
		for _, r := range roles {
			if err := tx.Exec(
				"UPDATE sys_role SET role_name = ?, remark = ?, role_sort = ? WHERE role_key = ?",
				r.name, r.remark, r.sort, r.key).Error; err != nil {
				return err
			}
		}

		// 4) 下线两个上号管理员模板
		var ids []int
		if err := tx.Raw("SELECT role_id FROM sys_role WHERE role_key IN ?",
			[]string{roleOffSuper, roleOffAdmin}).Scan(&ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return tx.Create(&common.Migration{Version: version}).Error
		}
		// 绑定：登录侧单角色列置 0（等待管理员重新分配），老框架的
		// 多对多残留行一并清（表在新链上可能不存在）
		if err := tx.Exec("UPDATE sys_user SET role_id = 0 WHERE role_id IN ?", ids).Error; err != nil {
			return err
		}
		if tx.Migrator().HasTable("sys_user_role") {
			if err := tx.Exec("DELETE FROM sys_user_role WHERE role_id IN ?", ids).Error; err != nil {
				return err
			}
		}
		if err := tx.Exec("DELETE FROM sys_role_menu WHERE role_id IN ?", ids).Error; err != nil {
			return err
		}
		for _, key := range []string{roleOffSuper, roleOffAdmin} {
			if err := tx.Exec("DELETE FROM casbin_rule WHERE ptype = 'p' AND v0 = ?", key).Error; err != nil {
				return err
			}
		}
		if err := tx.Exec("DELETE FROM sys_role WHERE role_id IN ?", ids).Error; err != nil {
			return err
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
