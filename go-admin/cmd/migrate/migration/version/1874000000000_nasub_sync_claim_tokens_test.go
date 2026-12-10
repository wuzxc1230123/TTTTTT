package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

func TestNasubSyncClaimTokensMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&common.Migration{}, &models.SupplyKeyChannel{}); err != nil {
		t.Fatalf("migrate base: %v", err)
	}
	const version = "1874000000000"
	if err := _1874000000000NasubSyncClaimTokens(db, version); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for _, column := range []string{"push_lease_token", "update_lease_token"} {
		if !db.Migrator().HasColumn(&models.SupplyKeyChannel{}, column) {
			t.Fatalf("claim token column %q is missing", column)
		}
	}
	row := models.SupplyKeyChannel{SiteId: 1, RuleId: 2, PushLeaseToken: "push-owner", UpdateLeaseToken: "update-owner"}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("create row with claim tokens: %v", err)
	}
	var loaded models.SupplyKeyChannel
	if err := db.First(&loaded, row.Id).Error; err != nil {
		t.Fatalf("load row: %v", err)
	}
	if loaded.PushLeaseToken != row.PushLeaseToken || loaded.UpdateLeaseToken != row.UpdateLeaseToken {
		t.Fatalf("claim tokens did not round trip: %+v", loaded)
	}
}
