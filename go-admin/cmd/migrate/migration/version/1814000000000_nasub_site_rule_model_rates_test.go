package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

// legacySiteRule1813 1813 时代的行形态：settle_rate / exclude_models 在场，
// model_rates 与 models 都还没出生——模拟 1813000000000 之后的存量库。
type legacySiteRule1813 struct {
	common.Model
	SiteId        int
	ChannelType   string
	GroupName     string
	Split         int
	SettleRate    float64
	ExcludeModels string
	Enabled       bool
	common.ModelTime
}

func (*legacySiteRule1813) TableName() string { return "nasub_site_push_rule" }

// 模型折扣迁移：1814 当年给 nasub_site_push_rule 补 model_rates 列；模型
// 明细（1830）接管后该列已退役，本迁移如今只剩 AutoMigrate 把存量表对齐
// 当前模型（补出 models 列）+ 记录版本，重放无害。
func TestNasubSiteRuleModelRatesMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&common.Migration{}, &legacySiteRule1813{}); err != nil {
		t.Fatalf("migrate legacy shape: %v", err)
	}
	if err := db.Create(&legacySiteRule1813{SiteId: 1, ChannelType: "anthropic",
		GroupName: "default", Split: 1, SettleRate: 1, ExcludeModels: "o3"}).Error; err != nil {
		t.Fatalf("seed row: %v", err)
	}
	if db.Migrator().HasColumn(&models.SitePushRule{}, "models") {
		t.Fatal("pre-migration table already has models")
	}

	const version = "1814000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1814000000000NasubSiteRuleModelRates(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// 存量表对齐当前模型：models 列补出来了，行原样保留
	if !db.Migrator().HasColumn(&models.SitePushRule{}, "models") {
		t.Fatal("models column missing after align")
	}
	var row legacySiteRule1813
	if err := db.First(&row, "site_id = 1").Error; err != nil {
		t.Fatalf("get row: %v", err)
	}
	if row.GroupName != "default" || row.ExcludeModels != "o3" {
		t.Fatalf("row = %+v, want untouched", row)
	}

	// 重放：记录被拿走后再跑一遍，结果不变
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var n int64
	if err := db.Model(&models.SitePushRule{}).Count(&n).Error; err != nil || n != 1 {
		t.Fatalf("rows after replay = %d (%v), want 1", n, err)
	}
}
