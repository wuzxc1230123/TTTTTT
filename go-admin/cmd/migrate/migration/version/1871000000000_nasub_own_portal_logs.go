package version

import (
	"runtime"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
	"gorm.io/gorm"
)

func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1871000000000NasubOwnPortalLogs)
}

func _1871000000000NasubOwnPortalLogs(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		api := adminmodels.SysApi{
			Id: 9677, Handle: "go-admin/app/nasub/apis.SupplyKeys.OwnPortalLogs",
			Title: "本人请求日志", Path: "/api/v1/nasub/portal/logs/mine", Type: "SYS", Action: "GET",
		}
		if err := upsert(tx, &adminmodels.SysApi{}, "id = ?", api.Id, &api); err != nil {
			return err
		}
		var roles []adminmodels.SysRole
		if err := tx.Where("role_key IN ?", []string{models.RoleKeyPortal, models.RoleKeyPortalSub}).Find(&roles).Error; err != nil {
			return err
		}
		for _, role := range roles {
			if err := tx.Exec("INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5) SELECT 'p', ?, ?, 'GET', '', '', '' WHERE NOT EXISTS (SELECT 1 FROM casbin_rule WHERE ptype='p' AND v0=? AND v1=? AND v2='GET')", role.RoleKey, api.Path, role.RoleKey, api.Path).Error; err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
