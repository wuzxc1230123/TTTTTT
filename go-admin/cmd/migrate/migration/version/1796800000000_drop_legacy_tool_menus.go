package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 上游三组死菜单整体下线：开发工具(/dev-tools, 60)、系统工具(/sys-tools,
// 537)、定时任务(/schedule, 459)。它们的处理器与前端页面在此前重构中已
// 删除,这里清掉菜单/接口/授权/表/字典的存量与种子兜底(三份 db 种子已
// 同步回改)。sys_tables/sys_columns/sys_job 的迁移模型保留:已发布迁移
// 仍 import 它们,新库路径是"先建后删",最终 schema 一致。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1796800000000DropLegacyToolMenus)
}

// legacyToolMenuIDs 是三组菜单的顶级目录、页面与按钮全集。
var legacyToolMenuIDs = []int{
	60, 61, 261, 262, 264, // dev-tools: 目录/Swagger/Gen/EditTable/Build
	269, 537, // sys-tools: ServerMonitor/目录
	459, 460, 461, 462, 463, 464, 471, // schedule: 目录/管理/按钮/日志
}

// legacyToolAPIPaths 是已无路由对应的接口登记(job/gen/monitor/swagger/
// form-generator/metrics)。按 path 删全部 method,幂等且不依赖 id 漂移。
var legacyToolAPIPaths = []string{
	"/api/v1/sysjob", "/api/v1/sysjob/:id",
	"/api/v1/job/remove/:id", "/api/v1/job/start/:id",
	"/api/v1/db/tables/page", "/api/v1/db/columns/page",
	"/api/v1/gen/toproject/:tableId", "/api/v1/gen/todb/:tableId",
	"/api/v1/gen/tabletree", "/api/v1/gen/preview/:tableId", "/api/v1/gen/apitofile/:tableId",
	"/api/v1/sys/tables/info", "/api/v1/sys/tables/info/:tableId", "/api/v1/sys/tables/page",
	"/api/v1/server-monitor", "/api/v1/metrics",
	"/swagger/*any", "/form-generator/*filepath",
}

func _1796800000000DropLegacyToolMenus(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 先删 sys_menu_api_rule 子行,否则 FK(sys_api_id / sys_menu_menu_id)
		// 会阻止 sys_api 与 sys_menu 的删除
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_menu_menu_id IN (?)", legacyToolMenuIDs)
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_api_id IN (SELECT id FROM sys_api WHERE path IN (?))", legacyToolAPIPaths)
		tx.Exec("DELETE FROM sys_api WHERE path IN (?)", legacyToolAPIPaths)
		tx.Exec("DELETE FROM casbin_rule WHERE v1 IN (?)", legacyToolAPIPaths)
		tx.Exec("DELETE FROM sys_role_menu WHERE menu_id IN (?)", legacyToolMenuIDs)
		tx.Exec("DELETE FROM sys_menu WHERE menu_id IN (?)", legacyToolMenuIDs)
		// job 字典:先数据后类型
		tx.Exec("DELETE FROM sys_dict_data WHERE dict_type IN ('sys_job_status', 'sys_job_group')")
		tx.Exec("DELETE FROM sys_dict_type WHERE dict_type IN ('sys_job_status', 'sys_job_group')")
		// 三模块自己的表;Migrator 走各方言的正确 DROP 形态
		_ = tx.Migrator().DropTable("sys_job", "sys_tables", "sys_columns")
		if tx.Dialector.Name() == "postgres" {
			tx.Exec("DROP SEQUENCE IF EXISTS sys_job_job_id_seq")
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
