package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
	"gorm.io/gorm"
)

func TestMergeAwsbProxy(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		t.Run(map[bool]string{false: "preserve references", true: "rollback conflict"}[conflict], func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			if err := db.AutoMigrate(&models.ChannelType{}, &models.ModelConfig{}, &models.SitePushRule{}, &models.DiscountGroupItem{}, &models.SupplyKey{}, &models.SupplyKeyChannel{}, &common.Migration{}); err != nil {
				t.Fatal(err)
			}
			for _, value := range []string{"awsb", "awsb_proxy"} {
				if err := db.Create(&models.ChannelType{Value: value, Name: value, TypeCode: 33, Enabled: true}).Error; err != nil {
					t.Fatal(err)
				}
			}
			model := models.ModelConfig{ChannelType: "awsb_proxy", Name: "claude", Enabled: true}
			rule := models.SitePushRule{ChannelType: "awsb_proxy", SiteId: 1, GroupName: "vip", Split: 1}
			key := models.SupplyKey{ChannelType: "awsb_proxy", Label: "history"}
			for _, row := range []interface{}{&model, &rule, &key} {
				if err := db.Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}
			if conflict {
				if err := db.Create(&models.ModelConfig{ChannelType: "awsb", Name: "claude"}).Error; err != nil {
					t.Fatal(err)
				}
			}
			err = _1866000000000NasubMergeAwsbProxy(db, "1866000000000")
			if conflict {
				if err == nil {
					t.Fatal("conflicting configs silently overwritten")
				}
				var count int64
				db.Model(&models.ChannelType{}).Where("value = ?", "awsb_proxy").Count(&count)
				if count != 1 {
					t.Fatal("failed migration deleted category")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := db.First(&rule, rule.Id).Error; err != nil {
				t.Fatal(err)
			}
			if rule.ChannelType != "awsb" || rule.GroupName != "vip" {
				t.Fatalf("rule changed: %+v", rule)
			}
			if err := db.First(&key, key.Id).Error; err != nil {
				t.Fatal(err)
			}
			if key.ChannelType != "awsb" || key.Label != "history" {
				t.Fatal("historical key lost")
			}
			var count int64
			db.Model(&models.ChannelType{}).Where("value = ?", "awsb_proxy").Count(&count)
			if count != 0 {
				t.Fatal("legacy category remains")
			}
			if err := _1866000000000NasubMergeAwsbProxy(db, "1866000000000"); err != nil {
				t.Fatal(err)
			}
		})
	}
}
