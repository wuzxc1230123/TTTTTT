package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
	"gorm.io/gorm"
)

func TestNasubOpenrouterTypes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.ChannelType{}, &models.ModelConfig{}, &common.Migration{}); err != nil {
		t.Fatal(err)
	}
	// 既有目录（1826 的 8 行里取两行做占位）：新行须排在末尾
	rows := []models.ChannelType{
		{Value: "anthropic", Name: "Anthropic", Sort: 1, Enabled: true},
		{Value: "vertexai_claude", Name: "Vertex AI Claude", Sort: 8, Enabled: true},
		// 管理员已手工建过 openrouter_claude（改名了）：一字不动
		{Value: "openrouter_claude", Name: "OR Claude", Sort: 99, Enabled: true},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := _1892000000000NasubOpenrouterTypes(db, "1892000000000"); err != nil {
		t.Fatal(err)
	}

	var orClaude models.ChannelType
	if err := db.Where("value = ?", "openrouter_claude").First(&orClaude).Error; err != nil {
		t.Fatal(err)
	}
	if orClaude.Name != "OR Claude" || orClaude.Sort != 99 {
		t.Fatalf("admin row clobbered: %+v", orClaude)
	}
	var orGemini models.ChannelType
	if err := db.Where("value = ?", "openrouter_gemini").First(&orGemini).Error; err != nil {
		t.Fatalf("openrouter_gemini missing: %v", err)
	}
	if orGemini.Sort != 100 { // MAX(sort)=99 → +2
		t.Fatalf("openrouter_gemini sort = %d, want 100（排到目录末尾）", orGemini.Sort)
	}
	if !orGemini.Enabled {
		t.Fatal("openrouter_gemini should be enabled")
	}

	// 模型名单：带厂商前缀（OpenRouter 直通上游），只补缺
	var count int64
	if err := db.Model(&models.ModelConfig{}).Where("channel_type = ?", "openrouter_claude").Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("openrouter_claude models = %d, want 3", count)
	}
	var geminiCount int64
	if err := db.Model(&models.ModelConfig{}).Where("channel_type = ?", "openrouter_gemini").Count(&geminiCount).Error; err != nil {
		t.Fatal(err)
	}
	if geminiCount != 8 {
		t.Fatalf("openrouter_gemini models = %d, want 8", geminiCount)
	}
	var row models.ModelConfig
	if err := db.Where("channel_type = ? AND model = ?", "openrouter_claude", "anthropic/claude-opus-4-5").First(&row).Error; err != nil {
		t.Fatalf("prefixed slug missing: %v", err)
	}
	if !row.Enabled {
		t.Fatal("seeded model should be enabled")
	}

	// 幂等：重跑不报错、管理员行与模型行不被翻改
	if err := _1892000000000NasubOpenrouterTypes(db, "1892000000000"); err != nil {
		t.Fatal(err)
	}
	if err := db.Where("value = ?", "openrouter_claude").First(&orClaude).Error; err != nil {
		t.Fatal(err)
	}
	if orClaude.Name != "OR Claude" || orClaude.Sort != 99 {
		t.Fatalf("rerun clobbered admin row: %+v", orClaude)
	}
	if err := db.Model(&models.ModelConfig{}).Where("channel_type = ?", "openrouter_claude").Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("rerun duplicated models: %d", count)
	}
}

// 目录表整体缺席（迁移链未跑全）：AutoMigrate 建表、零行插入幂等通过
func TestNasubOpenrouterTypesEmpty(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.ChannelType{}, &models.ModelConfig{}, &common.Migration{}); err != nil {
		t.Fatal(err)
	}
	if err := _1892000000000NasubOpenrouterTypes(db, "1892000000000"); err != nil {
		t.Fatal(err)
	}
	var types int64
	if err := db.Model(&models.ChannelType{}).Count(&types).Error; err != nil {
		t.Fatal(err)
	}
	if types != 2 {
		t.Fatalf("types = %d, want 2", types)
	}
	var models11 int64
	if err := db.Model(&models.ModelConfig{}).Count(&models11).Error; err != nil {
		t.Fatal(err)
	}
	if models11 != 11 { // 3 + 8
		t.Fatalf("models = %d, want 11", models11)
	}
}
