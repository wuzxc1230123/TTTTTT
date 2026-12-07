package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

func openRatePendingTables(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	// 旧形态的表（无 rate_pending 列）：迁移的 AutoMigrate 负责补列。
	if err := db.Exec(`CREATE TABLE nasub_settle_bill (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		created_at DATETIME, updated_at DATETIME, deleted_at INTEGER,
		supply_id INTEGER, bill_date TEXT, face_usd REAL)`).Error; err != nil {
		t.Fatalf("seed legacy table: %v", err)
	}
	if err := db.AutoMigrate(&common.Migration{}); err != nil {
		t.Fatalf("migrate version table: %v", err)
	}
	return db
}

// 迁移后：rate_pending 列就位（存量行为 NULL→false 读），重放幂等。
func TestBillRatePendingMigrationAddsColumn(t *testing.T) {
	db := openRatePendingTables(t)

	if err := db.Exec(`INSERT INTO nasub_settle_bill (bill_date, face_usd, deleted_at) VALUES ('2026-01-01', 5, 0)`).Error; err != nil {
		t.Fatalf("seed legacy row: %v", err)
	}
	if err := _1807500000000NasubBillRatePending(db, "1807500000000"); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var row models.SettleBill
	if err := db.First(&row, "bill_date = ?", "2026-01-01").Error; err != nil {
		t.Fatalf("read legacy row: %v", err)
	}
	if row.RatePending {
		t.Fatal("存量行应按 false 读（冻结时无待审批标记）")
	}

	// 幂等：抹掉版本记录重放，列不重建、行不丢。
	if err := db.Where("version = ?", "1807500000000").Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	if err := _1807500000000NasubBillRatePending(db, "1807500000000"); err != nil {
		t.Fatalf("re-run: %v", err)
	}
	var cnt int64
	db.Model(&models.SettleBill{}).Count(&cnt)
	if cnt != 1 {
		t.Fatalf("rows after re-run = %d, want 1", cnt)
	}
}
