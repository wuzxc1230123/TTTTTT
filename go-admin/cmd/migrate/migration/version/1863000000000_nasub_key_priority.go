package version

import (
	"runtime"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
	"gorm.io/gorm"
)

func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1863000000000NasubKeyPriority)
}

func _1863000000000NasubKeyPriority(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.SupplyKey{}, &models.SupplyKeyChannel{}); err != nil {
		return err
	}
	return db.Create(&common.Migration{Version: version}).Error
}
