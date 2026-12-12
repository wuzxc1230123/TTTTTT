package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
	"gorm.io/gorm"
)

// 列在（存量库形态）：1891 drop 掉 type_code，目录行保留。
func TestNasubDropTypeCode(t *testing.T) {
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
	if err := _1891000000000NasubDropTypeCode(db, "1891000000000"); err != nil {
		t.Fatal(err)
	}
	if db.Migrator().HasColumn(&models.ChannelType{}, "type_code") {
		t.Fatal("type_code column still present")
	}
	var row models.ChannelType
	if err := db.Where("value = ?", "openai").First(&row).Error; err != nil {
		t.Fatalf("catalog row lost: %v", err)
	}
	var applied common.Migration
	if err := db.Where("version = ?", "1891000000000").First(&applied).Error; err != nil {
		t.Fatalf("version not recorded: %v", err)
	}
	// 幂等：列已缺席重跑通过
	if err := _1891000000000NasubDropTypeCode(db, "1891000000000"); err != nil {
		t.Fatal(err)
	}
}
