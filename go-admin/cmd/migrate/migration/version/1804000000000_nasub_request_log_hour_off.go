package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 请求日志批次汇总下线：明细平铺后数字由页面自己聚合，服务端不再落汇总、
// 也不再提供批次汇总读侧。本迁移回收 1803500000000 / 1803700000000 播下的
// 汇总面——
//   - nasub_request_log_hour（小时汇总表，有则删：新库从未建过，天然跳过）
//   - nasub_request_log_cursor.rolled_until（汇总消费水位列，一并孤儿）
//   - sys_api 9585 / 9587（nasubApiP2Base+73/+75，RequestLogs.Supplies /
//     RequestLogOwn.OwnSupplies，GET /nasub/.../request-logs/supplies）
//   - casbin_rule 的两条 supplies 路径授权（任何角色）
//
// 明细表 / 游标表与两条明细接口（9586/9588）不动。历史无回删：已跑过的
// 迁移记录与菜单（页面仍在，改读明细）保留。幂等：Has 判断 + DELETE 天然
// 幂等。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1804000000000NasubRequestLogHourOff)
}

func _1804000000000NasubRequestLogHourOff(db *gorm.DB, version string) error {
	// 结构变更：MySQL 的 DDL 隐式提交，不进事务。Has 先问再删——表/列在新
	// 库上从未存在（1803500000000 已不再建它），跳过即可。
	if db.Migrator().HasTable("nasub_request_log_hour") {
		if err := db.Migrator().DropTable("nasub_request_log_hour"); err != nil {
			return err
		}
	}
	if db.Migrator().HasColumn("nasub_request_log_cursor", "rolled_until") {
		if err := db.Migrator().DropColumn("nasub_request_log_cursor", "rolled_until"); err != nil {
			return err
		}
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM sys_api WHERE id IN (?, ?)", nasubApiP2Base+73, nasubApiP2Base+75).Error; err != nil {
			return err
		}
		if err := tx.Exec(
			"DELETE FROM casbin_rule WHERE ptype = 'p' AND v2 = 'GET' AND v1 IN (?, ?)",
			"/api/v1/nasub/request-logs/supplies", "/api/v1/nasub/portal/request-logs/supplies").Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
