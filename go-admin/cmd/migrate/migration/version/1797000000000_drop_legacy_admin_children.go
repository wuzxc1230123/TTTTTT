package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「系统管理」子菜单精简:删除上游遗留的 部门/岗位/字典/参数列表/日志查询
// 页面与接口。用户/角色/菜单/接口/参数设置是登录与 casbin 授权链的必要面,
// 保留。sys_dept/sys_post/sys_login_log/sys_opera_log 表仍被用户/角色服务
// 与日志写入引用,只删菜单与查询接口;字典全链下线,两张表一并删除。
// 528 接口管理的 paths 种子误写为已不存在的 527 父级,这里顺带修正。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1797000000000DropLegacyAdminChildren)
}

// legacyAdminMenuIDs 是本轮下线的目录、页面与按钮全集。
var legacyAdminMenuIDs = []int{
	56, 228, 229, 230, 231, // 部门
	57, 232, 233, 234, 235, // 岗位
	58, 59, 236, 237, 238, 239, 240, 241, 242, 243, // 字典
	62, 244, 245, 246, 247, // 参数列表(CRUD 页;参数设置 540 保留)
	211, 212, 248, 249, 216, 250, 251, // 登录/操作日志查询
}

// legacyAdminAPIPaths 是上述页面与早已无路由的死登记。/configKey、
// /app-config、/set-config 与用户/角色/菜单/接口管理端点不在其中。
var legacyAdminAPIPaths = []string{
	"/api/v1/dept", "/api/v1/dept/:id", "/api/v1/deptTree",
	"/api/v1/post", "/api/v1/post/:id",
	"/api/v1/dict/type", "/api/v1/dict/type/:id", "/api/v1/dict/type-option-select",
	"/api/v1/dict/data", "/api/v1/dict/data/:dictCode", "/api/v1/dict-data/option-select",
	"/api/v1/config", "/api/v1/config/:id",
	"/api/v1/sys-login-log", "/api/v1/sys-login-log/:id",
	"/api/v1/sys-opera-log", "/api/v1/sys-opera-log/:id",
	// 无对应路由的旧登记
	"/api/v1/getCaptcha", "/api/v1/menuTreeselect", "/api/v1/menuids",
	"/api/v1/roleDeptTreeselect/:roleId", "/api/v1/ws",
	"/api/v1/syscategory", "/api/v1/syscategory/:id",
	"/api/v1/syscontent", "/api/v1/syscontent/:id",
	"/api/v1/sys-area-data", "/api/v1/file-dir", "/api/v1/file-dir/:id",
	"/api/v1/file-info", "/api/v1/file-info/:id", "/api/v1/user/pwd",
}

func _1797000000000DropLegacyAdminChildren(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 先删 sys_menu_api_rule 子行,否则 FK 会阻止 sys_api 与 sys_menu 的删除
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_menu_menu_id IN (?)", legacyAdminMenuIDs)
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_api_id IN (SELECT id FROM sys_api WHERE path IN (?))", legacyAdminAPIPaths)
		tx.Exec("DELETE FROM sys_api WHERE path IN (?)", legacyAdminAPIPaths)
		tx.Exec("DELETE FROM casbin_rule WHERE v1 IN (?)", legacyAdminAPIPaths)
		tx.Exec("DELETE FROM sys_role_menu WHERE menu_id IN (?)", legacyAdminMenuIDs)
		tx.Exec("DELETE FROM sys_menu WHERE menu_id IN (?)", legacyAdminMenuIDs)
		// 接口管理菜单的 paths 修正到真实父级 2(种子曾误写 527)
		tx.Exec("UPDATE sys_menu SET paths = '/0/2/528' WHERE menu_id = 528 AND paths <> '/0/2/528'")
		tx.Exec("UPDATE sys_menu SET paths = '/0/2/528/529' WHERE menu_id = 529 AND paths <> '/0/2/528/529'")
		tx.Exec("UPDATE sys_menu SET paths = '/0/2/528/531' WHERE menu_id = 531 AND paths <> '/0/2/528/531'")
		// 字典全链下线;其余表只删查询面,数据仍被运行时写入/引用
		_ = tx.Migrator().DropTable("sys_dict_data", "sys_dict_type")
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
