package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「数据预警」：nasub_data_alert 建表 + 查询接口与菜单。worker 的定期
// 同步发现金额回落（渠道消耗 / 站点额度单位比上次同步变少）即写入，
// 页面供后台两角色查看；工作台角色不授（供应商不碰数据质量）。
// 菜单 id 9526（9523-9525 为模板页按钮）、接口 id 9561（P2 段 9560 之后）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1796200000000NasubDataAlert)
}

func _1796200000000NasubDataAlert(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.DataAlert{}); err != nil {
			return err
		}
		api := adminmodels.SysApi{Id: 9561, Handle: "go-admin/app/nasub/apis.ReadSide.DataAlerts",
			Title: "数据预警", Path: "/api/v1/nasub/alerts", Type: "SYS", Action: "GET"}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}
		menu := adminmodels.SysMenu{MenuId: 9526, MenuName: "NaSubAlerts", Title: "数据预警",
			Icon: "warning", Path: "/nasub/alerts", MenuType: "C", ParentId: nasubAdminDirId,
			Component: "/nasub/alerts/index", Sort: 6, Visible: "0", IsFrame: "1"}
		menu.Paths = "/0/" + strconv.Itoa(nasubAdminDirId) + "/9526"
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", menu.MenuId, &menu); err != nil {
			return err
		}
		for _, key := range []string{roleNasubSuper, roleNasubAdmin} {
			if err := tx.Exec(
				"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
				key, api.Path, api.Action, key, api.Path, api.Action).Error; err != nil {
				return err
			}
			var r adminmodels.SysRole
			if err := tx.Where("role_key = ?", key).First(&r).Error; err != nil {
				continue // 角色模板被删：菜单授予跳过，代码不依赖角色
			}
			if err := tx.Exec(
				"INSERT INTO sys_role_menu (role_id, menu_id) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM sys_role_menu WHERE role_id = ? AND menu_id = ?)",
				r.RoleId, menu.MenuId, r.RoleId, menu.MenuId).Error; err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
