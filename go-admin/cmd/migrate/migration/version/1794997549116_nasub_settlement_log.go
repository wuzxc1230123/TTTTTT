package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「结账日志」页面：跨供应商查看所有人的结账流水。接口登记与授权
// （后台两角色），菜单挂「上号管理」目录；工作台角色不授（供应商看
// 自己的流水走已有的 /settlements）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549116NasubSettlementLog)
}

func _1794997549116NasubSettlementLog(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		row := adminmodels.SysApi{Id: nasubApiP2Base + 28, Handle: "go-admin/app/nasub/apis.ReadSide.AllSettlements",
			Title: "结账日志", Path: "/api/v1/nasub/settlements/all", Type: "SYS", Action: "GET"}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", row.Id, &row); err != nil {
			return err
		}
		roleID := func(key string) int {
			var r adminmodels.SysRole
			if err := tx.Where("role_key = ?", key).First(&r).Error; err != nil {
				return 0
			}
			return r.RoleId
		}
		grantMenus := func(roleID int, menuIDs ...int) error {
			for _, id := range menuIDs {
				if err := tx.Exec(
					"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
					roleID, id, roleID, id).Error; err != nil {
					return err
				}
			}
			return nil
		}
		menu := adminmodels.SysMenu{MenuId: 9520, MenuName: "NaSubSettlementLog", Title: "结账日志",
			Icon: "money", Path: "/nasub/settlement-log", MenuType: "C", ParentId: nasubAdminDirId,
			Component: "/nasub/settlement-log/index", Sort: 5, Visible: "0", IsFrame: "1"}
		menu.Paths = "/0/" + strconv.Itoa(nasubAdminDirId) + "/9520"
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", menu.MenuId, &menu); err != nil {
			return err
		}
		for _, key := range []string{roleNasubSuper, roleNasubAdmin} {
			if err := tx.Exec(
				"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
				key, row.Path, row.Action, key, row.Path, row.Action).Error; err != nil {
				return err
			}
			if id := roleID(key); id > 0 {
				if err := grantMenus(id, menu.MenuId); err != nil {
					return err
				}
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
