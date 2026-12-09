package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

// legacySitePushRule 按行折扣还在场的旧模型建表——模拟 1828000000000 之前
// 的存量库。真模型里字段已删，AutoMigrate 造不出该列，只能借这个影子结构
// 复刻旧 DDL（列名带反引号，与 GORM 建表形态一致）。
type legacySitePushRule struct {
	common.Model
	SiteId        int
	ChannelType   string
	GroupName     string
	Split         int
	SettleRate    float64
	ModelRates    string
	ExcludeModels string
	Enabled       bool
	common.ModelTime
}

func (*legacySitePushRule) TableName() string { return "nasub_site_push_rule" }

// 行折扣退场迁移：nasub_site_push_rule 删 settle_rate 列，模型折扣行原样
// 保留；重放无害。
func TestNasubSiteRuleDropSettleRateMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&common.Migration{}, &legacySitePushRule{}); err != nil {
		t.Fatalf("migrate legacy shape: %v", err)
	}
	if err := db.Create(&legacySitePushRule{SiteId: 1, ChannelType: "anthropic",
		GroupName: "default", Split: 1, SettleRate: 0.65,
		ModelRates: `{"claude-opus-4-5":0.1}`}).Error; err != nil {
		t.Fatalf("seed row: %v", err)
	}
	if !db.Migrator().HasColumn(&models.SitePushRule{}, "settle_rate") {
		t.Fatal("pre-migration table missing settle_rate")
	}

	const version = "1828000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1828000000000NasubSiteRuleDropSettleRate(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// 列已删；行与模型折扣原样保留（影子结构回读——真模型里已无这些字段）
	if db.Migrator().HasColumn(&models.SitePushRule{}, "settle_rate") {
		t.Fatal("settle_rate column still there")
	}
	var row legacySitePushRule
	if err := db.First(&row, "site_id = 1").Error; err != nil {
		t.Fatalf("get row: %v", err)
	}
	if row.ModelRates != `{"claude-opus-4-5":0.1}` {
		t.Fatalf("model_rates = %q, want untouched", row.ModelRates)
	}

	// 重放：记录被拿走后再跑一遍（此时列已不在，探列分支跳过），结果不变
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var n int64
	if err := db.Model(&models.SitePushRule{}).Count(&n).Error; err != nil || n != 1 {
		t.Fatalf("rows after replay = %d (%v), want 1", n, err)
	}
}
