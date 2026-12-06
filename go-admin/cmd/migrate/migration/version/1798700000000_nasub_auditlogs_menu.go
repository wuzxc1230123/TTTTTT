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
// 操作记录在此页可按人/动作/目标/结果/时间检索。接口 id 9568（9567 被旧镜像残留的 pools 请求日志行占用），
// 菜单 id 9531，Sort 8。只读页无按钮位；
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
		// 后台接口/菜单不再单独授角色模板：admin 的可见面走 sys_role_menu
		// 固化口径（1800700000000，AuthCheckRole 豁免 Enforce）。
		// 工作台角色不授（Casbin 白名单 + 硬边界）。
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
