package version

import (
	"runtime"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
	"gorm.io/gorm"
)

// 模型配置目录播种：nasub_type_models 自 1810 建表起就是空表、模型名单
// 一直靠管理员在页面上手工加，这里按 2026-12 时点各上游的真实清单把常用
// 模型一次性配齐（「模型配置」页与上传/推送共用这份可选名单）。取值口径：
//
//   - Claude：4.5 一代三档（Opus/Sonnet/Haiku 4.5）打头，4.1/4/3.7 老档兜底；
//   - OpenAI：gpt-5.2 旗舰（5.2/5.1/5 三代 + mini/nano 小档），4.1/4o 走量档，
//     o3/o4-mini 推理档；
//   - Gemini：4 代三档（carbon 旗舰 / neon 前沿 / hydrogen 快档）打头，
//     3.8/3.6/3.5 与 2.5 pro/flash 常用档兜底；
//   - Bedrock / Azure / Vertex 三个托管分类：Claude 与 Gemini 沿用裸名
//     （推送建渠道按裸名直传 new-api、站点侧自做映射，见 keys_push 与
//     service 测试的既有口径），不落各云的带前缀全限定 ID。
//
// 幂等：只补缺行——(channel_type, model) 已存在的行一根手指都不碰（目录
// 不做删除，管理员停用过的模型不许被种子悄悄启回来）；目录行缺席（迁移链
// 未跑全）零行插入幂等通过。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1868000000000NasubModelSeed)
}

// nasubModelSeed 八类分类的常用模型名单（顺序即页面展示顺序）。
var nasubModelSeed = []struct {
	Value  string
	Models []string
}{
	{Value: "anthropic", Models: []string{
		"claude-opus-4-5", "claude-sonnet-4-5", "claude-haiku-4-5",
		"claude-opus-4-1", "claude-opus-4", "claude-sonnet-4", "claude-3-7-sonnet", "claude-3-5-haiku",
	}},
	{Value: "openai", Models: []string{
		"gpt-5.2", "gpt-5.1", "gpt-5", "gpt-5-mini", "gpt-5-nano",
		"gpt-4.1", "gpt-4o", "gpt-4o-mini", "o3", "o4-mini",
	}},
	{Value: "ai_studio", Models: []string{
		"gemini-4-carbon", "gemini-4-neon", "gemini-4-hydrogen",
		"gemini-3.8-flash", "gemini-3.6-flash", "gemini-3.5-flash-lite",
		"gemini-2.5-pro", "gemini-2.5-flash",
	}},
	{Value: "awsb", Models: []string{
		"claude-opus-4-5", "claude-sonnet-4-5", "claude-haiku-4-5", "claude-opus-4-1",
	}},
	{Value: "azure", Models: []string{
		"gpt-5.2", "gpt-5.1", "gpt-5", "gpt-5-mini",
		"gpt-4.1", "gpt-4o", "gpt-4o-mini", "o3", "o4-mini",
	}},
	{Value: "azure_claude", Models: []string{
		"claude-opus-4-5", "claude-sonnet-4-5", "claude-haiku-4-5",
	}},
	{Value: "vertexai", Models: []string{
		"gemini-4-carbon", "gemini-4-neon", "gemini-4-hydrogen",
		"gemini-3.8-flash", "gemini-3.6-flash", "gemini-3.5-flash-lite",
		"gemini-2.5-pro", "gemini-2.5-flash",
	}},
	{Value: "vertexai_claude", Models: []string{
		"claude-opus-4-5", "claude-sonnet-4-5", "claude-haiku-4-5",
	}},
}

func _1868000000000NasubModelSeed(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		for i := range nasubModelSeed {
			for _, name := range nasubModelSeed[i].Models {
				var count int64
				if err := tx.Model(&models.ModelConfig{}).
					Where("channel_type = ? AND model = ?", nasubModelSeed[i].Value, name).
					Count(&count).Error; err != nil {
					return err
				}
				if count > 0 {
					continue
				}
				row := models.ModelConfig{ChannelType: nasubModelSeed[i].Value, Name: name, Enabled: true}
				if err := tx.Create(&row).Error; err != nil {
					return err
				}
			}
		}
		return tx.Where(common.Migration{Version: version}).FirstOrCreate(&common.Migration{Version: version}).Error
	})
}
