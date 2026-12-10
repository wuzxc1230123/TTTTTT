package version

import (
	"testing"

	"github.com/glebarez/sqlite"
	"go-admin/app/nasub/models"
	common "go-admin/common/models"
	"gorm.io/gorm"
)

func TestNasubModelSeed(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.ModelConfig{}, &common.Migration{}); err != nil {
		t.Fatal(err)
	}
	// 管理员已加过的行：停用态不许被种子启回来、也不许插重名第二行
	// （列带 default:true，Create 零值 bool 会被默认值顶掉，建完再显式停用）
	admin := models.ModelConfig{ChannelType: "anthropic", Name: "claude-opus-4-5", Enabled: true}
	if err := db.Create(&admin).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&models.ModelConfig{}).Where("id = ?", admin.Id).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if err := _1868000000000NasubModelSeed(db, "1868000000000"); err != nil {
		t.Fatal(err)
	}
	var want = map[string]int{
		"anthropic": 8, "openai": 10, "ai_studio": 8, "awsb": 4,
		"azure": 9, "azure_claude": 3, "vertexai": 8, "vertexai_claude": 3,
	}
	for value, n := range want {
		var count int64
		if err := db.Model(&models.ModelConfig{}).Where("channel_type = ?", value).Count(&count).Error; err != nil {
			t.Fatal(err)
		}
		if int(count) != n {
			t.Fatalf("%s rows = %d, want %d", value, count, n)
		}
	}
	// 管理员的停用行原样保留（一行、仍停用）
	var kept models.ModelConfig
	if err := db.Where("channel_type = ? AND model = ?", "anthropic", "claude-opus-4-5").First(&kept).Error; err != nil {
		t.Fatal(err)
	}
	if kept.Id != admin.Id || kept.Enabled {
		t.Fatalf("admin row altered: id=%d enabled=%v", kept.Id, kept.Enabled)
	}
	// 打头行抽查：旗舰模型在位
	var flagship models.ModelConfig
	if err := db.Where("channel_type = ? AND model = ?", "openai", "gpt-5.2").First(&flagship).Error; err != nil {
		t.Fatal("gpt-5.2 not seeded")
	}
	if !flagship.Enabled {
		t.Fatal("seed row disabled")
	}
	// 幂等：重跑不增行
	if err := _1868000000000NasubModelSeed(db, "1868000000000"); err != nil {
		t.Fatal(err)
	}
	var total int64
	if err := db.Model(&models.ModelConfig{}).Count(&total).Error; err != nil {
		t.Fatal(err)
	}
	sum := 0
	for _, n := range want {
		sum += n
	}
	if total != int64(sum) {
		t.Fatalf("rerun grew rows: %d, want %d", total, sum)
	}
}

// 目录行整体缺席（迁移链未跑全）：零行插入幂等通过
func TestNasubModelSeedEmpty(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.ModelConfig{}, &common.Migration{}); err != nil {
		t.Fatal(err)
	}
	if err := _1868000000000NasubModelSeed(db, "1868000000000"); err != nil {
		t.Fatal(err)
	}
	var total int64
	if err := db.Model(&models.ModelConfig{}).Count(&total).Error; err != nil {
		t.Fatal(err)
	}
	if total != 53 {
		t.Fatalf("rows = %d, want 53", total)
	}
}
