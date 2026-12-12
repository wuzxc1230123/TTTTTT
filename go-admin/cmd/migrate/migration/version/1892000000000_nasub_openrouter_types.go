package version

import (
	"runtime"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
	"gorm.io/gorm"
)

// OpenRouter 两个变体上线（openrouter_claude / openrouter_gemini），照
// azure_claude / vertexai_claude 的「入口分类 × 模型家族」拆分模式：
//
//   - 目录行：追加到 sort 末尾（MAX(sort)+1、+2，与「新分类排到目录末尾」
//     的页面语义一致）；只补缺行——管理员已手工建过的行一字不动；
//   - 模型名单：OpenRouter 渠道（new-api 类型 20）是 OpenAI 协议直通，
//     模型名原样透传上游，而 OpenRouter 的模型 slug 必须带厂商前缀
//     （anthropic/…、google/…）——这是它与 Bedrock/Azure/Vertex「裸名直
//     传、站点侧自做映射」的关键差异（见 1868 播种注释）。名单与 1868 的
//     anthropic / ai_studio 逐条对齐、只加前缀，后续新档位仍由管理员在
//     模型配置页维护；
//   - 不播种类型码：类型映射自 2026-12-12 起收敛在 newapi adapter 的
//     channel_type_codes.go（openrouter 系 → 20），目录保持平台中立。
//
// 幂等：目录与模型名单都只补缺行；目录行缺席（迁移链未跑全）零行插入
// 幂等通过（模型名单行随目录行同事务补齐，外键语义靠目录先插保证）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1892000000000NasubOpenrouterTypes)
}

// nasubOpenrouterTypeSeed 两个变体的目录行。
var nasubOpenrouterTypeSeed = []struct {
	Value string
	Name  string
}{
	{Value: "openrouter_claude", Name: "OpenRouter Claude"},
	{Value: "openrouter_gemini", Name: "OpenRouter Gemini"},
}

// nasubOpenrouterModelSeed 两个变体的模型名单：与 1868 的 anthropic /
// ai_studio 清单逐条对齐，加 OpenRouter 的厂商前缀。
var nasubOpenrouterModelSeed = []struct {
	Value  string
	Models []string
}{
	{Value: "openrouter_claude", Models: []string{
		"anthropic/claude-opus-4-5", "anthropic/claude-sonnet-4-5", "anthropic/claude-haiku-4-5",
	}},
	{Value: "openrouter_gemini", Models: []string{
		"google/gemini-4-carbon", "google/gemini-4-neon", "google/gemini-4-hydrogen",
		"google/gemini-3.8-flash", "google/gemini-3.6-flash", "google/gemini-3.5-flash-lite",
		"google/gemini-2.5-pro", "google/gemini-2.5-flash",
	}},
}

func _1892000000000NasubOpenrouterTypes(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&models.ChannelType{}, &models.ModelConfig{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		for i := range nasubOpenrouterTypeSeed {
			var count int64
			if err := tx.Model(&models.ChannelType{}).
				Where("value = ?", nasubOpenrouterTypeSeed[i].Value).Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				continue // 管理员已手工登记：名字/排序都不覆盖
			}
			var maxSort int
			if err := tx.Model(&models.ChannelType{}).
				Select("COALESCE(MAX(sort), 0)").Scan(&maxSort).Error; err != nil {
				return err
			}
			row := &models.ChannelType{
				Value: nasubOpenrouterTypeSeed[i].Value, Name: nasubOpenrouterTypeSeed[i].Name,
				Sort: maxSort + 1, Enabled: true,
			}
			if err := tx.Create(row).Error; err != nil {
				return err
			}
		}
		for i := range nasubOpenrouterModelSeed {
			for _, name := range nasubOpenrouterModelSeed[i].Models {
				var count int64
				if err := tx.Model(&models.ModelConfig{}).
					Where("channel_type = ? AND model = ?", nasubOpenrouterModelSeed[i].Value, name).
					Count(&count).Error; err != nil {
					return err
				}
				if count > 0 {
					continue
				}
				row := models.ModelConfig{ChannelType: nasubOpenrouterModelSeed[i].Value, Name: name, Enabled: true}
				if err := tx.Create(&row).Error; err != nil {
					return err
				}
			}
		}
		return tx.Where(common.Migration{Version: version}).FirstOrCreate(&common.Migration{Version: version}).Error
	})
}
