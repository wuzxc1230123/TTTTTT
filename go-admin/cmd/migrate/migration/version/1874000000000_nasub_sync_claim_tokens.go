package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// Give each push and lifecycle claim a unique owner token. Expiration
// timestamps remain useful for recovery, but no longer double as ownership.
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1874000000000NasubSyncClaimTokens)
}

func _1874000000000NasubSyncClaimTokens(db *gorm.DB, version string) error {
	m := db.Migrator()
	for _, field := range []string{"PushLeaseToken", "UpdateLeaseToken"} {
		if !m.HasColumn(&models.SupplyKeyChannel{}, field) {
			if err := m.AddColumn(&models.SupplyKeyChannel{}, field); err != nil {
				return err
			}
		}
	}
	return db.Create(&common.Migration{Version: version}).Error
}
