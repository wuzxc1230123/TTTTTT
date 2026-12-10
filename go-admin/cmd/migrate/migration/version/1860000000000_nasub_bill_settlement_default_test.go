package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

// 账单结算标记列收紧：老库的 NULL 行归零、列收成 NOT NULL DEFAULT 0，
// 重放无害。
func TestNasubBillSettlementDefaultMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&common.Migration{}, &models.SettlementBill{}); err != nil {
		t.Fatalf("migrate base: %v", err)
	}
	// 播两行账单（一结一未结），再把表退回老形态：1854000000000 用
	// AutoMigrate 给存量表补列时，可空列上老行落 NULL——sqlite 不支持改
	// 列，CTAS 重建丢掉列上的 NOT NULL/DEFAULT，与迁移前的老库同形。
	seed := []models.SettlementBill{
		{SupplierUserId: 101, BillDate: "2026-12-08", UsageUsd: 3.5, AmountUsd: 2.8, SettlementId: 7},
		{SupplierUserId: 102, BillDate: "2026-12-08", UsageUsd: 1.0, AmountUsd: 0.2},
	}
	for i := range seed {
		if err := db.Create(&seed[i]).Error; err != nil {
			t.Fatalf("seed bill %d: %v", i, err)
		}
	}
	for _, ddl := range []string{
		`CREATE TABLE bill_legacy AS SELECT * FROM nasub_settlement_bill`,
		`DROP TABLE nasub_settlement_bill`,
		`ALTER TABLE bill_legacy RENAME TO nasub_settlement_bill`,
		`UPDATE nasub_settlement_bill SET settlement_id = NULL WHERE supplier_user_id = 102`,
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("rebuild legacy shape [%s]: %v", ddl, err)
		}
	}

	// 迁移前：列可空、老行 settlement_id 为 NULL（界面上显示「未结算」的那行）
	if nullable := settlementIdNotNull(t, db); nullable {
		t.Fatalf("settlement_id nullable before migrate, want legacy nullable column")
	}

	const version = "1860000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1860000000000NasubBillSettlementDefault(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// ---- NULL 归零、已结行不动、列收紧为 NOT NULL ----
	var nullRow models.SettlementBill
	if err := db.Where("supplier_user_id = ?", 102).First(&nullRow).Error; err != nil {
		t.Fatalf("load null row: %v", err)
	}
	if nullRow.SettlementId != 0 {
		t.Fatalf("legacy NULL row settlement_id = %d, want 0", nullRow.SettlementId)
	}
	var settledRow models.SettlementBill
	if err := db.Where("supplier_user_id = ?", 101).First(&settledRow).Error; err != nil {
		t.Fatalf("load settled row: %v", err)
	}
	if settledRow.SettlementId != 7 {
		t.Fatalf("settled row settlement_id = %d, want untouched 7", settledRow.SettlementId)
	}
	if !settlementIdNotNull(t, db) {
		t.Fatalf("settlement_id still nullable after migrate, want NOT NULL")
	}
	// 版本行落上
	var n int64
	if err := db.Model(&common.Migration{}).Where("version = ?", version).Count(&n).Error; err != nil || n != 1 {
		t.Fatalf("migration version rows = %d (%v), want 1", n, err)
	}

	// ---- 重放：记录被拿走后再跑一遍，值不变、版本行不重复 ----
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("rerun")
	var after models.SettlementBill
	if err := db.Where("supplier_user_id = ?", 102).First(&after).Error; err != nil {
		t.Fatalf("reload after rerun: %v", err)
	}
	if after.SettlementId != 0 {
		t.Fatalf("rerun changed settlement_id to %d, want 0", after.SettlementId)
	}
	if err := db.Model(&common.Migration{}).Where("version = ?", version).Count(&n).Error; err != nil || n != 1 {
		t.Fatalf("migration version rows after rerun = %d (%v), want 1", n, err)
	}
}

// settlementIdNotNull 读 PRAGMA table_info 里 settlement_id 的 notnull 标记。
func settlementIdNotNull(t *testing.T, db *gorm.DB) bool {
	t.Helper()
	var rows []struct {
		Name    string `gorm:"column:name"`
		NotNull int    `gorm:"column:notnull"` // PRAGMA 列名是 notnull，gorm 默认 snake 会拆成 not_null 对不上
	}
	if err := db.Raw("PRAGMA table_info(nasub_settlement_bill)").Scan(&rows).Error; err != nil {
		t.Fatalf("table_info: %v", err)
	}
	for i := range rows {
		if rows[i].Name == "settlement_id" {
			return rows[i].NotNull == 1
		}
	}
	t.Fatalf("settlement_id column missing in table_info")
	return false
}
