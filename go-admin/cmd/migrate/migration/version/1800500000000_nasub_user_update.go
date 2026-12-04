package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 供应商管理页（/nasub/users）补「修改」操作（此前整页只有
// 创建/设为供应商/取消/结账，账号建错只能重建）：按钮位 9519
// （nasub:users:update）、接口 PUT /api/v1/nasub/users/:id（sys_api 9577，
// 9576 已被折扣模板段占用）与两个管理角色的授权 + casbin 策略。
// 9519 曾是已下线的「使用日志」页（1796100000000 删除），此处复用为按钮位。
//
// 幂等：菜单/接口 upsert、授权与策略 NOT EXISTS。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1800500000000NasubUserUpdate)
}

const (
	nasubUsersUpdateMenu  = 9519 // 供应商管理页的「修改」按钮位（9518 之后）
	nasubUserUpdateApiId  = 9577 // sys_api id 段（9576 之后）
	nasubUserUpdatePath   = "/api/v1/nasub/users/:id"
	nasubUserUpdateMethod = "PUT"
)

func _1800500000000NasubUserUpdate(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		button := adminmodels.SysMenu{MenuId: nasubUsersUpdateMenu, MenuName: "NaSubUsersUpdate",
			Title: "修改", MenuType: "F", ParentId: nasubUsersMenu, Permission: "nasub:users:update",
			Sort: 3, Visible: "0", IsFrame: "1", Paths: "/0/9500/9516/" + strconv.Itoa(nasubUsersUpdateMenu)}
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", button.MenuId, &button); err != nil {
			return err
		}
		api := adminmodels.SysApi{Id: nasubUserUpdateApiId,
			Handle: "go-admin/app/nasub/apis.Suppliers.UpdateSupplier", Title: "修改供应商",
			Path: nasubUserUpdatePath, Type: "SYS", Action: nasubUserUpdateMethod}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}

		roleID := func(key string) int {
			var r adminmodels.SysRole
			if err := tx.Where("role_key = ?", key).First(&r).Error; err != nil {
				return 0
			}
			return r.RoleId
		}
		for _, key := range []string{roleNasubSuper, roleNasubAdmin} {
			if id := roleID(key); id > 0 {
				if err := tx.Exec(
					"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
					id, nasubUsersUpdateMenu, id, nasubUsersUpdateMenu).Error; err != nil {
					return err
				}
			}
			if err := tx.Exec(
				"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
				key, nasubUserUpdatePath, nasubUserUpdateMethod, key, nasubUserUpdatePath, nasubUserUpdateMethod).Error; err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
