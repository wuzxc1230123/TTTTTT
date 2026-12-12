package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
	"gorm.io/gorm"
)

// seedTypeCodeColumn 手工补出 type_code 列并填码——列不在模型上（2026-12-12
// 起退役，1827 垫片建列、1891 drop），测试里模拟 1831 播种后的库态。
func seedTypeCodeColumn(t *testing.T, db *gorm.DB, codes map[string]int) {
	t.Helper()
	if err := db.Exec("ALTER TABLE nasub_channel_types ADD COLUMN `type_code` INTEGER DEFAULT 0").Error; err != nil {
		t.Fatal(err)
	}
	for value, code := range codes {
		if err := db.Exec("UPDATE nasub_channel_types SET type_code = ? WHERE value = ?", code, value).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// readTypeCode 裸列读回一行 type_code。
func readTypeCode(t *testing.T, db *gorm.DB, value string) int {
	t.Helper()
	var code int
	if err := db.Raw("SELECT type_code FROM nasub_channel_types WHERE value = ?", value).Scan(&code).Error; err != nil {
		t.Fatal(err)
	}
	return code
}

func TestNasubClaudeTypeCodes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.ChannelType{}, &common.Migration{}); err != nil {
		t.Fatal(err)
	}
	rows := []models.ChannelType{
		{Value: "azure", Name: "Azure OpenAI", Sort: 5, Enabled: true},
		// 管理员已补的码不动
		{Value: "azure_claude", Name: "Azure Claude", Sort: 6, Enabled: true},
		{Value: "vertexai", Name: "Vertex AI Gemini", Sort: 7, Enabled: true},
		// 留 0 的变体补上
		{Value: "vertexai_claude", Name: "Vertex AI Claude", Sort: 8, Enabled: true},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	seedTypeCodeColumn(t, db, map[string]int{"azure": 3, "azure_claude": 99, "vertexai": 41})
	if err := _1867000000000NasubClaudeTypeCodes(db, "1867000000000"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		value string
		code  int
	}{
		{"azure", 3}, {"azure_claude", 99}, {"vertexai", 41}, {"vertexai_claude", 41},
	} {
		if got := readTypeCode(t, db, want.value); got != want.code {
			t.Fatalf("%s type_code = %d, want %d", want.value, got, want.code)
		}
	}
	// 幂等：重跑不报错、码不被翻改
	if err := _1867000000000NasubClaudeTypeCodes(db, "1867000000000"); err != nil {
		t.Fatal(err)
	}
	if got := readTypeCode(t, db, "azure_claude"); got != 99 {
		t.Fatalf("rerun clobbered admin code: %d", got)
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
	seedTypeCodeColumn(t, db, nil)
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
