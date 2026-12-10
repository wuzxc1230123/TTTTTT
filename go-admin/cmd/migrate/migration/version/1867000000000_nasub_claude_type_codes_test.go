package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
	"gorm.io/gorm"
)

func TestNasubClaudeTypeCodes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.ChannelType{}, &common.Migration{}); err != nil {
		t.Fatal(err)
	}
	rows := []models.ChannelType{
		{Value: "azure", Name: "Azure OpenAI", Sort: 5, Enabled: true, TypeCode: 3},
		// 管理员已补的码不动
		{Value: "azure_claude", Name: "Azure Claude", Sort: 6, Enabled: true, TypeCode: 99},
		{Value: "vertexai", Name: "Vertex AI Gemini", Sort: 7, Enabled: true, TypeCode: 41},
		// 留 0 的变体补上
		{Value: "vertexai_claude", Name: "Vertex AI Claude", Sort: 8, Enabled: true},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := _1867000000000NasubClaudeTypeCodes(db, "1867000000000"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct{ value string; code int }{
		{"azure", 3}, {"azure_claude", 99}, {"vertexai", 41}, {"vertexai_claude", 41},
	} {
		var row models.ChannelType
		if err := db.Where("value = ?", want.value).First(&row).Error; err != nil {
			t.Fatal(err)
		}
		if row.TypeCode != want.code {
			t.Fatalf("%s type_code = %d, want %d", want.value, row.TypeCode, want.code)
		}
	}
	// 幂等：重跑不报错、码不被翻改
	if err := _1867000000000NasubClaudeTypeCodes(db, "1867000000000"); err != nil {
		t.Fatal(err)
	}
	var row models.ChannelType
	if err := db.Where("value = ?", "azure_claude").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.TypeCode != 99 {
		t.Fatalf("rerun clobbered admin code: %d", row.TypeCode)
	}
}

// 目录行整体缺席（迁移链未跑全）：零行更新幂等通过
func TestNasubClaudeTypeCodesEmpty(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.ChannelType{}, &common.Migration{}); err != nil {
		t.Fatal(err)
	}
	if err := _1867000000000NasubClaudeTypeCodes(db, "1867000000000"); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Model(&models.ChannelType{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("unexpected rows: %d", count)
	}
}
