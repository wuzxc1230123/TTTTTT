package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 审计查询链路下线：「操作记录」页已先行拆除（1794997549117），本次删
// 无人调用的 GET /nasub/auditlogs 接口登记与 casbin，并拆掉恒空的
// ip/forwarded_for/user_agent 列（含 ip 前缀索引）。审计表只写不读，
// worker 按保留期清理（audit purge），需要看记录时直查数据库。
// 9100 号种子已同步回改，这里兜底已跑过旧迁移的库。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1796300000000NasubDropAuditApi)
}

func _1796300000000NasubDropAuditApi(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		const path = "/api/v1/nasub/auditlogs"
		// 先删 sys_menu_api_rule 子行，否则 FK 会阻止 sys_api 的删除
		tx.Exec("DELETE FROM sys_menu_api_rule WHERE sys_api_id IN (SELECT id FROM sys_api WHERE path = ?)", path)
		tx.Exec("DELETE FROM sys_api WHERE path = ?", path)
		tx.Exec("DELETE FROM casbin_rule WHERE v1 = ?", path)
		// 恒空的三列：索引随列一起删（MySQL 与 PG 均如此）
		for _, col := range []string{"ip", "forwarded_for", "user_agent"} {
			if tx.Migrator().HasColumn("nasub_audit_log", col) {
				if err := tx.Migrator().DropColumn("nasub_audit_log", col); err != nil {
					return err
				}
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
