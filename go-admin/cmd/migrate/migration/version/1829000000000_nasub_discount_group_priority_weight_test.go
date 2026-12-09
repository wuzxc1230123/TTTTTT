package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

func openDiscountGroupColumnsEnv(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&common.Migration{}, &models.DiscountGroup{}); err != nil {
		t.Fatalf("migrate base: %v", err)
	}
	return db
}

// 折扣分组补列迁移：priority / weight 两列 AutoMigrate 落齐，默认 0，重放
// 无害。
func TestNasubDiscountGroupPriorityWeightMigration(t *testing.T) {
	db := openDiscountGroupColumnsEnv(t)
	const version = "1829000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1829000000000NasubDiscountGroupPriorityWeight(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// ---- 两列存在且缺省 0：AutoMigrate 补出列后旧行读出来就是零值 ----
	type probeRow struct {
		Priority int `gorm:"column:priority"`
		Weight   int `gorm:"column:weight"`
	}
	var probe probeRow
	if err := db.Model(&models.DiscountGroup{}).
		Select("priority", "weight").Scan(&probe).Error; err != nil {
		t.Fatalf("probe new columns: %v", err)
	}
	if probe.Priority != 0 || probe.Weight != 0 {
		t.Fatalf("defaults = %+v, want zeros", probe)
	}

	// ---- 重放无害：忘掉版本记录再跑一遍，两列与默认值不变 ----
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var versionRows int64
	if err := db.Model(&common.Migration{}).Where("version = ?", version).Count(&versionRows).Error; err != nil || versionRows != 1 {
		t.Fatalf("version rows = %d (%v), want 1", versionRows, err)
	}
	var after probeRow
	if err := db.Model(&models.DiscountGroup{}).
		Select("priority", "weight").Scan(&after).Error; err != nil {
		t.Fatalf("probe after replay: %v", err)
	}
	if after != probe {
		t.Fatalf("after replay = %+v, want %+v", after, probe)
	}
}
