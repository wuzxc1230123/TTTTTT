package version

import (
	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
	"gorm.io/gorm"
	"runtime"
)

func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1876000000000NasubSyncCheckpoints)
}

func _1876000000000NasubSyncCheckpoints(db *gorm.DB, version string) error {
	for _, table := range []struct {
		model  interface{}
		fields []string
	}{
		{&models.SupplyKeyChannel{}, []string{"PushBatchName", "StateScanToken"}},
		{&models.Site{}, []string{"StateScanPage", "StateScanToken", "StateScanStartedAt"}},
		{&models.KeyLogCursor{}, []string{"PageStart", "PageEnd", "NextPage"}},
	} {
		for _, field := range table.fields {
			if !db.Migrator().HasColumn(table.model, field) {
				if err := db.Migrator().AddColumn(table.model, field); err != nil {
					return err
				}
			}
		}
	}
	if !db.Migrator().HasIndex(&models.SupplyKeyChannel{}, "PushBatchName") {
		if err := db.Migrator().CreateIndex(&models.SupplyKeyChannel{}, "PushBatchName"); err != nil {
			return err
		}
	}
	return db.Create(&common.Migration{Version: version}).Error
}
