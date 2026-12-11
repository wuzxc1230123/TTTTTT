package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1880000001000NasubIngestedLogsStateReadback)
}

func _1880000001000NasubIngestedLogsStateReadback(db *gorm.DB, version string) error {
	for _, table := range []struct {
		model  interface{}
		fields []string
	}{
		{&models.KeyRequestLog{}, []string{"IngestedAt"}},
		{&models.KeyErrorLog{}, []string{"IngestedAt"}},
		{&models.KeyLogCursor{}, []string{"StopAfter", "StoppedAt"}},
		{&models.Site{}, []string{"StateReadNextAt"}},
		{&models.SupplyKeyChannel{}, []string{"StateReadStatus", "StateReadChangedAt", "StateSnapshotChangedAt", "StateReadErrorSince"}},
	} {
		if !db.Migrator().HasTable(table.model) {
			continue
		}
		for _, field := range table.fields {
			if !db.Migrator().HasColumn(table.model, field) {
				if err := db.Migrator().AddColumn(table.model, field); err != nil {
					return err
				}
			}
		}
	}
	if db.Migrator().HasTable(&models.KeyRequestLog{}) {
		if err := db.Exec("UPDATE nasub_key_request_log SET ingested_at = created_at WHERE ingested_at = 0").Error; err != nil {
			return err
		}
		if !db.Migrator().HasIndex(&models.KeyRequestLog{}, "idx_nasub_key_log_ingested") {
			if err := db.Migrator().CreateIndex(&models.KeyRequestLog{}, "idx_nasub_key_log_ingested"); err != nil {
				return err
			}
		}
	}
	if db.Migrator().HasTable(&models.KeyErrorLog{}) {
		if err := db.Exec("UPDATE nasub_key_error_log SET ingested_at = created_at WHERE ingested_at = 0").Error; err != nil {
			return err
		}
	}
	for _, index := range []struct {
		model interface{}
		name  string
	}{
		{&models.KeyErrorLog{}, "idx_nasub_key_err_ingested"},
		{&models.Site{}, "idx_nasub_site_state_read_next_at"},
		{&models.SupplyKeyChannel{}, "idx_nasub_supply_key_channel_state_read_status"},
	} {
		if db.Migrator().HasTable(index.model) && !db.Migrator().HasIndex(index.model, index.name) {
			if err := db.Migrator().CreateIndex(index.model, index.name); err != nil {
				return err
			}
		}
	}
	if err := db.AutoMigrate(&models.ChannelStateScanSeen{}); err != nil {
		return err
	}
	return db.Create(&common.Migration{Version: version}).Error
}
