package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 供货管理侧的「上号」独立页（/nasub/admin/upload）：工作台 /portal/upload
// 的后台复刻——前端同一共享面板 UploadPanel 的薄包装（NaSubAdminUpload），
// 后端也是同一条上号接口：proof 对供应商豁免不变（路由层），管理员保留
// 二次验证。菜单 id 9534、按钮位 9535（9533 之后）；权限串沿用
// nasub:channels:add（与 9511/9611 并存无害，先例见 1798100000000）——
// 接口与 casbin 白名单 1794997549100 已授后台两角色，无需新增。排 Sort 7：
// 数据预警（6）之后、操作日志（8）之前，腾出的位置是已下线的实时账单
// （9530，见 1800800000000）。版本号取 1800900000000：1800800000000 已被
// 同批的实时账单下线清理迁移占用（注册表按版本号去重，同号注册会被静默
// 覆盖——见 _1800800000000NasubDropRequestLogs）。admin 角色不在此授予：
// 1800700000000 起 admin 的菜单在「角色管理」里配。幂等：upsert + 授权
// NOT EXISTS，可重复执行。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1800900000000NasubAdminUploadMenu)
}

func _1800900000000NasubAdminUploadMenu(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		page := adminmodels.SysMenu{MenuId: 9534, MenuName: "NaSubAdminUpload", Title: "上号",
			Icon: "upload", Path: "/nasub/admin/upload", MenuType: "C", ParentId: nasubAdminDirId,
			Component: "/nasub/admin/upload/index", Sort: 7, Visible: "0", IsFrame: "1"}
		page.Paths = "/0/" + strconv.Itoa(page.ParentId) + "/" + strconv.Itoa(page.MenuId)
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", page.MenuId, &page); err != nil {
			return err
		}
		button := adminmodels.SysMenu{MenuId: 9535, MenuName: "NaSubAdminUploadAdd", Title: "提交供货",
			MenuType: "F", ParentId: page.MenuId, Permission: "nasub:channels:add", Sort: 1,
			Visible: "0", IsFrame: "1",
			Paths: "/0/" + strconv.Itoa(page.ParentId) + "/" + strconv.Itoa(page.MenuId) + "/9535"}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", button.MenuId, &button); err != nil {
			return err
		}
		// 菜单与按钮位授后台两角色（与 1798700000000 同口径）；供应商工作台
		// 不动——它的入口是 9610，路由上另有 SupplierGuard 硬边界。
		for _, key := range []string{roleNasubSuper, roleNasubAdmin} {
			var r adminmodels.SysRole
			if err := tx.Where("role_key = ?", key).First(&r).Error; err != nil {
				continue // 角色模板被删：菜单授予跳过，代码不依赖角色
			}
			for _, menuId := range []int{page.MenuId, button.MenuId} {
				if err := tx.Exec(
					"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
					r.RoleId, menuId, r.RoleId, menuId).Error; err != nil {
					return err
				}
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
