package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

func TestNasubIngestedLogsStateReadbackUpgradePreservesRows(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		"CREATE TABLE nasub_key_request_log (site_id INTEGER, log_id INTEGER, created_at INTEGER, PRIMARY KEY (site_id, log_id, created_at))",
		"CREATE TABLE nasub_key_error_log (site_id INTEGER, log_id INTEGER, created_at INTEGER, PRIMARY KEY (site_id, log_id, created_at))",
		"CREATE TABLE nasub_key_log_cursor (site_id INTEGER PRIMARY KEY, cursor_at INTEGER, backlog_from INTEGER)",
		"CREATE TABLE nasub_site (id INTEGER PRIMARY KEY, name TEXT)",
		"CREATE TABLE nasub_supply_key_channel (id INTEGER PRIMARY KEY, site_id INTEGER, state TEXT)",
		"INSERT INTO nasub_key_request_log VALUES (7, 11, 1800000000)",
		"INSERT INTO nasub_key_log_cursor VALUES (7, 1800000000, 0)",
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.AutoMigrate(&common.Migration{}); err != nil {
		t.Fatal(err)
	}
	for pass := 0; pass < 2; pass++ {
		if err := _1880000001000NasubIngestedLogsStateReadback(db, "1880000001000"); err != nil {
			t.Fatal(err)
		}
		if err := db.Where("version = ?", "1880000001000").Delete(&common.Migration{}).Error; err != nil {
			t.Fatal(err)
		}
	}
	var requestLog struct {
		CreatedAt  int64
		IngestedAt int64
	}
	if err := db.Table("nasub_key_request_log").Select("created_at, ingested_at").Where("site_id = ? AND log_id = ?", 7, 11).Take(&requestLog).Error; err != nil {
		t.Fatal(err)
	}
	if requestLog.CreatedAt != 1_800_000_000 || requestLog.IngestedAt != 1_800_000_000 {
		t.Fatalf("request log migration changed accounting day: %+v", requestLog)
	}
	var cursor struct {
		CursorAt  int64
		StopAfter int64
		StoppedAt int64
	}
	if err := db.Table("nasub_key_log_cursor").Select("cursor_at, stop_after, stopped_at").Where("site_id = ?", 7).Take(&cursor).Error; err != nil {
		t.Fatal(err)
	}
	if cursor.CursorAt != 1_800_000_000 || cursor.StopAfter != 0 || cursor.StoppedAt != 0 {
		t.Fatalf("cursor migration changed checkpoint: %+v", cursor)
	}
	if !db.Migrator().HasTable(&models.ChannelStateScanSeen{}) {
		t.Fatal("durable state scan seen table was not created")
	}
	for _, index := range []struct {
		model interface{}
		name  string
	}{
		{&models.KeyRequestLog{}, "idx_nasub_key_log_ingested"},
		{&models.KeyErrorLog{}, "idx_nasub_key_err_ingested"},
		{&models.Site{}, "idx_nasub_site_state_read_next_at"},
		{&models.SupplyKeyChannel{}, "idx_nasub_supply_key_channel_state_read_status"},
	} {
		if !db.Migrator().HasIndex(index.model, index.name) {
			t.Fatalf("missing index %s", index.name)
		}
	}
}
