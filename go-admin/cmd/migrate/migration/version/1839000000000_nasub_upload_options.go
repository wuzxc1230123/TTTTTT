package version

import (
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	"gorm.io/gorm"
	"runtime"
 common "go-admin/common/models"
)

func init() {
	_, file, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(file), func(db *gorm.DB, version string) error {
		if err := db.AutoMigrate(&models.SupplyKey{}, &models.SupplyKeyChannel{}); err != nil {
			return err
		}
		return db.Create(&common.Migration{Version: version}).Error
	})
}
