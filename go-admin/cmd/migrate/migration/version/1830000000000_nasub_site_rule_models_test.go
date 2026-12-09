package version

import (
	"encoding/json"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	common "go-admin/common/models"
)

// legacySiteRuleModels 行折扣已删、模型明细未上场的中间形态——模拟
// 1830000000000 之前的存量库（model_rates 是 {"名字": 折扣} 的 JSON 对象，
// exclude_models 是逗号分隔黑名单）。
type legacySiteRuleModels struct {
	common.Model
	SiteId        int
	ChannelType   string
	GroupName     string
	Split         int
	ModelRates    string
	ExcludeModels string
	Enabled       bool
	common.ModelTime
}

func (*legacySiteRuleModels) TableName() string { return "nasub_site_push_rule" }

// 模型明细迁移：model_rates 的键 → 启用行（折扣原样），exclude_models 的
// 名字 → 停用行（面值 1）；两列退场、软删行同样转换；重放无害。
func TestNasubSiteRuleModelsMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&common.Migration{}, &legacySiteRuleModels{}); err != nil {
		t.Fatalf("migrate legacy shape: %v", err)
	}
	rows := []legacySiteRuleModels{
		{SiteId: 1, ChannelType: "anthropic", GroupName: "default", Split: 1,
			ModelRates: `{"claude-opus-4-5":0.1,"glm-4":0}`, ExcludeModels: "gpt-5.2, claude-haiku-4-5 ,"},
		{SiteId: 2, ChannelType: "openai", GroupName: "vip", Split: 2, ModelRates: ``, ExcludeModels: ``},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatalf("seed row %d: %v", i, err)
		}
	}
	// 软删行也要有一致的数据形态
	if err := db.Delete(&legacySiteRuleModels{}, "site_id = 2").Error; err != nil {
		t.Fatalf("soft delete row: %v", err)
	}

	const version = "1830000000000"
	run := func(stage string) {
		t.Helper()
		if err := _1830000000000NasubSiteRuleModels(db, version); err != nil {
			t.Fatalf("%s: migrate: %v", stage, err)
		}
	}
	run("first")

	// 旧列退场，新列就位
	if db.Migrator().HasColumn(&models.SitePushRule{}, "model_rates") ||
		db.Migrator().HasColumn(&models.SitePushRule{}, "exclude_models") {
		t.Fatal("legacy columns still there")
	}
	type line struct {
		Model   string  `json:"model"`
		Rate    float64 `json:"rate"`
		Enabled bool    `json:"enabled"`
	}
	assertLines := func(siteId int, want []line) {
		t.Helper()
		var raw string
		if err := db.Unscoped().Model(&models.SitePushRule{}).
			Select("models").Where("site_id = ?", siteId).
			Row().Scan(&raw); err != nil {
			t.Fatalf("read models of site %d: %v", siteId, err)
		}
		var got []line
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatalf("parse models of site %d (%q): %v", siteId, raw, err)
		}
		if len(got) != len(want) {
			t.Fatalf("site %d lines = %+v, want %+v", siteId, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("site %d line %d = %+v, want %+v (all: %+v)", siteId, i, got[i], want[i], got)
			}
		}
	}
	// 折扣键按名字序 → 启用行；黑名单按提交顺序 → 停用行（面值 1）；同名不重复
	assertLines(1, []line{
		{Model: "claude-opus-4-5", Rate: 0.1, Enabled: true},
		{Model: "glm-4", Rate: 0, Enabled: true},
		{Model: "gpt-5.2", Rate: 1, Enabled: false},
		{Model: "claude-haiku-4-5", Rate: 1, Enabled: false},
	})
	// 空数据行 → 空数组
	assertLines(2, []line{})

	// 重放：记录被拿走后再跑一遍（旧列已不在，转换分支跳过），结果不变
	if err := db.Where("version = ?", version).Delete(&common.Migration{}).Error; err != nil {
		t.Fatalf("forget the first run: %v", err)
	}
	run("replay")
	var n int64
	// 软删行也在转换范围里，计数用 Unscoped
	if err := db.Unscoped().Model(&models.SitePushRule{}).Count(&n).Error; err != nil || n != 2 {
		t.Fatalf("rows after replay = %d (%v), want 2", n, err)
	}
}
