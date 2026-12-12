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
				if err := db.Create(&models.ChannelType{Value: value, Name: value, Enabled: true}).Error; err != nil {
					t.Fatal(err)
				}
			}
			// type_code 列不在模型上（2026-12-12 起退役，1827 垫片建列到
			// 1891 drop 为止）：测试里手工补列补码，模拟 1831 播种后的库态。
			if err := db.Exec("ALTER TABLE nasub_channel_types ADD COLUMN `type_code` INTEGER DEFAULT 0").Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Exec("UPDATE nasub_channel_types SET type_code = 33").Error; err != nil {
				t.Fatal(err)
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
