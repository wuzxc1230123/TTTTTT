package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 供应商/子供应商账号启停：翻 sys_user.status（"2" 启用 / "1" 停用）。
// 框架登录按 status='2' 取账号（common/middleware/handler/login.go），停用
// 即登录被拒；供应商可达的接口挂 ActiveGuard（每请求复核，兜住已签发的旧
// JWT——JWT 无吊销，滑续期会让旧令牌一直活着）。三件事：
//
//  1. sys_api 9596/9597：管理面 POST /nasub/users/:id/status（供应商管理页）
//     与工作台面 POST /nasub/portal/subs/:id/status（总代的子供应商页）；
//  2. 供应商管理页按钮位 9521（nasub:users:status，9518 与 9519 之后的空闲
//     号），admin 角色授 sys_role_menu（admin 账号豁免 Enforce，无需
//     casbin 行——1800700000000 起的口径）；
//  3. 总代角色（nasub_portal_master）的 casbin 策略对工作台启停路由。
//
// 幂等：接口/按钮 upsert、授权与策略 NOT EXISTS。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1807400000000NasubSupplierStatus)
}

const (
	nasubUsersStatusMenu = 9521  // 供应商管理页「启停」按钮位（9520 之后的首个空闲号）
	nasubStatusApiBase   = 9596  // sys_api 段（broadcast 的 9595 之后）
	nasubAdminStatusPath = "/api/v1/nasub/users/:id/status"
	nasubSubStatusPath   = "/api/v1/nasub/portal/subs/:id/status"
)

func _1807400000000NasubSupplierStatus(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		apis := []adminmodels.SysApi{
			{Id: nasubStatusApiBase, Handle: "go-admin/app/nasub/apis.Suppliers.SetSupplierStatus",
				Title: "供应商账号启停", Path: nasubAdminStatusPath, Type: "SYS", Action: "POST"},
			{Id: nasubStatusApiBase + 1, Handle: "go-admin/app/nasub/apis.Suppliers.SetSubSupplierStatus",
				Title: "子供应商账号启停", Path: nasubSubStatusPath, Type: "SYS", Action: "POST"},
		}
		for i := range apis {
			if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", apis[i].Id, &apis[i]); err != nil {
				return err
			}
		}

		button := adminmodels.SysMenu{MenuId: nasubUsersStatusMenu, MenuName: "NaSubUsersStatus",
			Title: "启停", MenuType: "F", ParentId: nasubUsersMenu, Permission: "nasub:users:status",
			Sort: 4, Visible: "0", IsFrame: "1", Paths: "/0/9500/" + strconv.Itoa(nasubUsersMenu) + "/" + strconv.Itoa(nasubUsersStatusMenu)}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", button.MenuId, &button); err != nil {
			return err
		}

		var admin adminmodels.SysRole
		if err := tx.Where("role_key = ?", "admin").First(&admin).Error; err != nil {
			return err // 基础种子必然建 admin 角色；缺角色说明库未初始化
		}
		if err := tx.Exec(
			"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
			admin.RoleId, button.MenuId, admin.RoleId, button.MenuId).Error; err != nil {
			return err
		}

		key := roleNasubPortalMaster
		if err := tx.Exec(
			"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
			key, nasubSubStatusPath, "POST", key, nasubSubStatusPath, "POST").Error; err != nil {
			return err
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
