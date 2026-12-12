package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
	"gorm.io/gorm"
)

// type_code 列已在（存量库形态）：1827 幂等跳过，不动列也不动码。
func TestNasubTypeCodeColumnAlreadyThere(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.ChannelType{}, &common.Migration{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.ChannelType{Value: "openai", Name: "OpenAI", Sort: 2, Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ALTER TABLE nasub_channel_types ADD COLUMN `type_code` INTEGER DEFAULT 0").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE nasub_channel_types SET type_code = 1 WHERE value = 'openai'").Error; err != nil {
		t.Fatal(err)
	}
	if err := _1826500000000NasubTypeCodeColumn(db, "1826500000000"); err != nil {
		t.Fatal(err)
	}
	if got := readTypeCode(t, db, "openai"); got != 1 {
		t.Fatalf("existing code clobbered: %d", got)
	}
	var applied common.Migration
	if err := db.Where("version = ?", "1826500000000").First(&applied).Error; err != nil {
		t.Fatalf("version not recorded: %v", err)
	}
}

// 列缺席（fresh install 形态：1826 的 AutoMigrate 已不含该字段）：1827 建列，
// 1831 的裸列播种才能跑通。
func TestNasubTypeCodeColumnFreshInstall(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.ChannelType{}, &common.Migration{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.ChannelType{Value: "anthropic", Name: "Anthropic", Sort: 1, Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := _1826500000000NasubTypeCodeColumn(db, "1826500000000"); err != nil {
		t.Fatal(err)
	}
	// 列已建：能写入并读回（模拟 1831 播种路径）
	if err := db.Exec("UPDATE nasub_channel_types SET type_code = 14 WHERE value = 'anthropic'").Error; err != nil {
		t.Fatalf("column missing after shim: %v", err)
	}
	if got := readTypeCode(t, db, "anthropic"); got != 14 {
		t.Fatalf("seeded code readback = %d, want 14", got)
	}
}
