package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「实时账单」：渠道请求日志页（后台 + 工作台），读侧只读、无新表——
// 数据是查询时对渠道所在 new-api 的 /api/log/ 实时代理（service 层
// RequestLogs；日志同步链路已下线，不落库）。接口 id 9566（9565 之后），
// 菜单 id 后台 9530（9529 之后）、工作台 9612（9611 之后）。只读页无按钮位。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1798200000000NasubRequestLogs)
}

func _1798200000000NasubRequestLogs(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		api := adminmodels.SysApi{Id: 9566, Handle: "go-admin/app/nasub/apis.Channels.GetChannelRequestLogs",
			Title: "渠道请求日志", Path: "/api/v1/nasub/channels/:id/logs", Type: "SYS", Action: "GET"}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}
		menus := []adminmodels.SysMenu{
			{MenuId: 9530, MenuName: "NaSubAdminRequestLogs", Title: "实时账单", Icon: "list",
				Path: "/nasub/admin/request-logs", MenuType: "C", ParentId: nasubAdminDirId,
				Component: "/nasub/admin/request-logs/index", Sort: 7, Visible: "0", IsFrame: "1"},
			{MenuId: 9612, MenuName: "NaSubPortalRequestLogs", Title: "实时账单", Icon: "list",
				Path: "/portal/request-logs", MenuType: "C", ParentId: 9600, // 工作台目录
				Component: "/nasub/portal/request-logs/index", Sort: 2, Visible: "0", IsFrame: "1"},
		}
		for i := range menus {
			menu := &menus[i]
			menu.Paths = "/0/" + strconv.Itoa(menu.ParentId) + "/" + strconv.Itoa(menu.MenuId)
			if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", menu.MenuId, menu); err != nil {
				return err
			}
		}
		// 接口三角色都授（门户/后台共用一个 API，范围由 Caller 决定）；
		// 菜单按侧授予：后台菜单给两后台角色，工作台菜单给 portal。
		grants := map[string][]int{
			roleNasubSuper:  {9530},
			roleNasubAdmin:  {9530},
			roleNasubPortal: {9612},
		}
		for _, key := range []string{roleNasubSuper, roleNasubAdmin, roleNasubPortal} {
			if err := tx.Exec(
				"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
				key, api.Path, api.Action, key, api.Path, api.Action).Error; err != nil {
				return err
			}
			var r adminmodels.SysRole
			if err := tx.Where("role_key = ?", key).First(&r).Error; err != nil {
				continue // 角色模板被删：菜单授予跳过，代码不依赖角色
			}
			for _, menuId := range grants[key] {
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
