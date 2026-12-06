package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 请求日志游标行的欠账列（debt_lo/debt_hi，0 = 无欠账）：断流/触顶截断的
// 窗口把未读底段记成独立区间，与游标同事务落库、重启后由 Plan 读回。此前
// 欠账只在写者内存里，断流和下一次补读之间一次崩溃就把这段永久跳过
// （窗口重叠只有 120 秒，够不到）。旧行经 ADD COLUMN 的 DEFAULT 补 0，即
// 「无欠账」，行为不变。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1806000000000NasubRequestLogDebt)
}

func _1806000000000NasubRequestLogDebt(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.RequestLogCursor{}); err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
