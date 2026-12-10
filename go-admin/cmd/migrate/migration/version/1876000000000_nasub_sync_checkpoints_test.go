package version

import (
	"github.com/glebarez/sqlite"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
	"gorm.io/gorm"
	"testing"
)

func TestNasubSyncCheckpointsUpgradePreservesExistingRows(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"CREATE TABLE nasub_supply_key_channel (id INTEGER PRIMARY KEY, state TEXT, channel_name TEXT)",
		"CREATE TABLE nasub_site (id INTEGER PRIMARY KEY, name TEXT)",
		"CREATE TABLE nasub_key_log_cursor (site_id INTEGER PRIMARY KEY, cursor_at INTEGER, backlog_from INTEGER)",
		"INSERT INTO nasub_supply_key_channel VALUES (1, 'pushing', 'existing-batch')",
		"INSERT INTO nasub_site VALUES (1, 'existing-site')",
		"INSERT INTO nasub_key_log_cursor VALUES (1, 12345, 12000)",
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.AutoMigrate(&common.Migration{}); err != nil {
		t.Fatal(err)
	}
	for pass := 0; pass < 2; pass++ {
		if err := _1876000000000NasubSyncCheckpoints(db, "1876000000000"); err != nil {
			t.Fatal(err)
		}
		if err := db.Where("version = ?", "1876000000000").Delete(&common.Migration{}).Error; err != nil {
			t.Fatal(err)
		}
	}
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
				t.Fatalf("missing column %s", field)
			}
		}
	}
	var row struct{ State, ChannelName, PushBatchName string }
	if err := db.Table("nasub_supply_key_channel").Where("id = 1").Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.State != "pushing" || row.ChannelName != "existing-batch" || row.PushBatchName != "" {
		t.Fatalf("existing channel changed: %+v", row)
	}
	var cursor models.KeyLogCursor
	if err := db.First(&cursor, "site_id = 1").Error; err != nil {
		t.Fatal(err)
	}
	if cursor.CursorAt != 12345 || cursor.BacklogFrom != 12000 || cursor.NextPage != 0 {
		t.Fatalf("existing cursor changed: %+v", cursor)
	}
}
