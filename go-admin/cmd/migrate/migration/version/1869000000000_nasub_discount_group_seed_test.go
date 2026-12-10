package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
	"gorm.io/gorm"
)

func TestNasubDiscountGroupSeed(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.DiscountGroup{}, &common.Migration{}); err != nil {
		t.Fatal(err)
	}
	if err := _1869000000000NasubDiscountGroupSeed(db, "1869000000000"); err != nil {
		t.Fatal(err)
	}
	var row models.DiscountGroup
	if err := db.Where("name = ?", "基础分组").First(&row).Error; err != nil {
		t.Fatal("seed row missing")
	}
	if !row.Enabled || row.Priority != 500 || row.Weight != 500 {
		t.Fatalf("seed row wrong: enabled=%v priority=%d weight=%d", row.Enabled, row.Priority, row.Weight)
	}
	// 幂等：管理员改过的组不被种子翻回去，也不长第二行
	if err := db.Model(&models.DiscountGroup{}).Where("id = ?", row.Id).
		Updates(map[string]interface{}{"enabled": false, "priority": 5, "weight": 7}).Error; err != nil {
		t.Fatal(err)
	}
	if err := _1869000000000NasubDiscountGroupSeed(db, "1869000000000"); err != nil {
		t.Fatal(err)
	}
	var after models.DiscountGroup
	if err := db.Where("name = ?", "基础分组").First(&after).Error; err != nil {
		t.Fatal(err)
	}
	if after.Id != row.Id || after.Enabled || after.Priority != 5 || after.Weight != 7 {
		t.Fatalf("admin edits clobbered: %+v", after)
	}
	var count int64
	if err := db.Model(&models.DiscountGroup{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("rows = %d, want 1", count)
	}
}

// 表缺席（迁移链未跑全）：零行插入幂等通过
func TestNasubDiscountGroupSeedEmpty(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.DiscountGroup{}, &common.Migration{}); err != nil {
		t.Fatal(err)
	}
	if err := _1869000000000NasubDiscountGroupSeed(db, "1869000000000"); err != nil {
		t.Fatal(err)
	}
	if err := _1869000000000NasubDiscountGroupSeed(db, "1869000000000"); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Model(&models.DiscountGroup{}).Where("name = ?", "基础分组").Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("rows = %d, want 1", count)
	}
}
