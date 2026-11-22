package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 工作台「结账记录」改用 /settlements/all 的分页表格（服务端按供应商本人
// user_id 过滤）：给供应商角色授该接口。管理侧授权不变。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1794997549118NasubPortalSettlementsAll)
}

func _1794997549118NasubPortalSettlementsAll(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(
			"INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', 'nasub_portal', '/api/v1/nasub/settlements/all', 'GET', '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0='nasub_portal' AND v1='/api/v1/nasub/settlements/all' AND v2='GET')",
		).Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
