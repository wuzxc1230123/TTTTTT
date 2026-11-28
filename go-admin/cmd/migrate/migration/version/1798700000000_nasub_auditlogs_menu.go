package version

import (
	"runtime"
	"strconv"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「操作日志」页（供货管理 · 后台专用）：nasub_audit_log 的查询入口——
// 服务层埋点 + middleware.Audit 兜底（1798700000000 同期上线）写入的
// 操作记录在此页可按人/动作/目标/结果/时间检索。接口 id 9568（9566 之后；9567 被旧镜像残留的 pools 请求日志行占用），
// 菜单 id 9531（9530 之后），排实时账单后（Sort 8）。只读页无按钮位；
// 工作台不挂菜单（供应商不进后台日志，路由上另有 SupplierGuard 硬边界）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1798700000000NasubAuditlogsMenu)
}

func _1798700000000NasubAuditlogsMenu(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		api := adminmodels.SysApi{Id: 9568, Handle: "go-admin/app/nasub/apis.AuditLogs.GetPage",
			Title: "操作日志查询", Path: "/api/v1/nasub/auditlogs", Type: "SYS", Action: "GET"}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}
		menu := adminmodels.SysMenu{MenuId: 9531, MenuName: "NaSubAdminAuditLogs", Title: "操作日志", Icon: "clipboard",
			Path: "/nasub/admin/auditlogs", MenuType: "C", ParentId: nasubAdminDirId,
			Component: "/nasub/admin/auditlogs/index", Sort: 8, Visible: "0", IsFrame: "1"}
		menu.Paths = "/0/" + strconv.Itoa(menu.ParentId) + "/" + strconv.Itoa(menu.MenuId)
		if err := upsert(tx, &adminmodels.SysMenu{}, "menu_id = ?", menu.MenuId, &menu); err != nil {
			return err
		}
		// 接口只授后台两角色；菜单同授。工作台角色不授（Casbin 白名单 + 硬边界）。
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
