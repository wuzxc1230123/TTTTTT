package version

import (
	"runtime"

	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 密钥请求日志上线（每分钟一轮的定时同步 + 密钥页「请求日志」明细），三件事：
//
//  1. nasub_key_request_log / nasub_key_log_cursor AutoMigrate（明细与游标；
//     AutoMigrate 幂等）；
//  2. sys_api 9639 登记（GET /nasub/keys/:submitId/logs——9636-9638 已被
//     上传与两个查询端点取走）；
//  3. casbin_rule 播种：新端点给「供应商」「子供应商」两角色补策略行
//     （与 1832000000000 同口径——工作台路由不在豁免表，非 admin 全靠
//     显式策略行放行）。
//
// 幂等：AutoMigrate、upsert、NOT EXISTS 播策略；角色未播种零行通过。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1833000000000NasubKeyLogs)
}

const nasubSupplyKeysLogApi = 9639 // sys_api id：请求日志端点

func _1833000000000NasubKeyLogs(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.KeyRequestLog{}, &models.KeyLogCursor{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// ---- 1. 接口登记 ----
		api := adminmodels.SysApi{
			Id: nasubSupplyKeysLogApi, Handle: "go-admin/app/nasub/apis.SupplyKeys.Logs",
			Title: "提交的请求日志", Path: "/api/v1/nasub/keys/:submitId/logs", Type: "SYS", Action: "GET",
		}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}

		// ---- 2. casbin 策略：两工作台角色 ----
		var roles []adminmodels.SysRole
		if err := tx.Where("role_key IN ?", []string{models.RoleKeyPortal, models.RoleKeyPortalSub}).
			Find(&roles).Error; err != nil {
			return err
		}
		for _, role := range roles {
			if err := tx.Exec(
				"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, ?, '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2=?)",
				role.RoleKey, api.Path, api.Action, role.RoleKey, api.Path, api.Action).Error; err != nil {
				return err
			}
		}

		return tx.Create(&common.Migration{Version: version}).Error
	})
}
