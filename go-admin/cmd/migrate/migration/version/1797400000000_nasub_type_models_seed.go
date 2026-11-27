package version

import (
	"runtime"
	"strings"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 「可选模型」初始种子：给 8 个供应商类型各配一份现役模型清单，装好即有
// 可选范围（页面可增删改，此后模型上新走页面配置，不再加迁移）。
//
// 名单来源（2026-11 汇总，只收现役代际）：
//   - new-api 的 relay/channel/{openai,claude,gemini,zhipu_4v,aws,vertex} 各
//     ModelList / 模型映射键——种子必须先过「站点路由得了」这一关：AWS 与
//     Vertex 的 Claude 名单正是 new-api 端映射表里有的键，映射表没有的名字
//     （如 Bedrock 的 fable/5 系）不种，种了也路由不了；
//   - sub2api 的前端 useModelWhitelist.ts / 后端 domain 常量里的更新代模型
//     （gpt-6/5.6/5.4、claude-5 系、gemini-3.5+、glm-5 系）补齐 new-api
//     ModelList 尚未收录的部分。
//
// 种子只 insert-if-absent：管理员先在页面配过的类型保持原样；重跑（部分失败
// 恢复）也不会改回种子值——它是初始默认，不是同步源。文件名时间戳须晚于
// 1797300000000（建表与菜单）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1797400000000NasubTypeModelsSeed)
}

// typeModelsSeed 键 = new-api 渠道号（models.AllowedChannelTypes 号段）。
// 顺序即「可选模型」页与模板多选的展示顺序（新代际在前）。
var typeModelsSeed = map[int][]string{
	// OpenAI（1）：gpt-6/5.x 现役 + o 系列 + 图像
	1: {
		// GPT-6 / 6.x
		"gpt-6.2-sol", "gpt-6.2-astra", "gpt-6.1-sol", "gpt-6.1-terra", "gpt-6-sol", "gpt-6-luna", "gpt-6", "gpt-6-astra",
		// GPT-5.6 / 5.5
		"gpt-5.6", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "gpt-5.5",
		// GPT-5.4
		"gpt-5.4", "gpt-5.4-pro", "gpt-5.4-pro-2026-03-05", "gpt-5.4-2026-03-05", "gpt-5.4-mini",
		// GPT-5.3 / Codex
		"gpt-5.3-chat-latest", "gpt-5.3-codex", "gpt-5.3-codex-spark", "codex-auto-review",
		// GPT-5.2
		"gpt-5.2", "gpt-5.2-2025-12-11", "gpt-5.2-chat-latest", "gpt-5.2-pro", "gpt-5.2-pro-2025-12-11", "gpt-5.2-codex",
		// GPT-5.1
		"gpt-5.1", "gpt-5.1-2025-11-13", "gpt-5.1-chat-latest", "gpt-5.1-codex", "gpt-5.1-codex-mini", "gpt-5.1-codex-max",
		// GPT-5
		"gpt-5", "gpt-5-2025-08-07", "gpt-5-chat-latest", "gpt-5-pro", "gpt-5-pro-2025-10-06", "gpt-5-mini", "gpt-5-mini-2025-08-07", "gpt-5-nano", "gpt-5-nano-2025-08-07", "gpt-5-codex",
		// GPT-4.1 / 4o / o 系列
		"gpt-4.1", "gpt-4.1-mini", "gpt-4.1-nano",
		"gpt-4o", "gpt-4o-mini", "chatgpt-4o-latest",
		"o3", "o3-pro", "o4-mini",
		"gpt-4o-audio-preview", "gpt-4o-realtime-preview",
		// 图像
		"gpt-image-1", "gpt-image-1-mini", "gpt-image-1.5", "gpt-image-2", "gpt-image-2.5-flare", "gpt-image-2.5-sunburst", "gpt-image-2.6-flare", "gpt-image-2.6-sunburst",
	},
	// Azure（3）：部署名与 OpenAI 模型名同口径（new-api 走 openai 适配器）
	3: {
		"gpt-6.2-sol", "gpt-6.2-astra", "gpt-6.1-sol", "gpt-6.1-terra", "gpt-6-sol", "gpt-6-luna", "gpt-6", "gpt-6-astra",
		"gpt-5.6", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "gpt-5.5",
		"gpt-5.4", "gpt-5.4-pro", "gpt-5.4-2026-03-05", "gpt-5.4-mini",
		"gpt-5.3-chat-latest", "gpt-5.3-codex", "gpt-5.3-codex-spark", "codex-auto-review",
		"gpt-5.2", "gpt-5.2-chat-latest", "gpt-5.2-pro", "gpt-5.2-codex",
		"gpt-5.1", "gpt-5.1-chat-latest", "gpt-5.1-codex", "gpt-5.1-codex-mini", "gpt-5.1-codex-max",
		"gpt-5", "gpt-5-chat-latest", "gpt-5-pro", "gpt-5-mini", "gpt-5-nano", "gpt-5-codex",
		"gpt-4.1", "gpt-4.1-mini", "gpt-4.1-nano",
		"gpt-4o", "gpt-4o-mini", "chatgpt-4o-latest",
		"o3", "o3-pro", "o4-mini",
		"gpt-4o-audio-preview", "gpt-4o-realtime-preview",
		"gpt-image-1", "gpt-image-1-mini", "gpt-image-1.5",
	},
	// Anthropic（14）：claude-5 系 + 4.x 现役（-thinking/-max 为真实请求名）
	14: {
		// Claude 5 系列
		"claude-opus-5", "claude-opus-5-5", "claude-sonnet-5", "claude-sonnet-5-5", "claude-haiku-5-5",
		"claude-fable-5", "claude-fable-5-1", "claude-fable-5-2", "claude-mythos-5-2",
		// Opus 4.8 / 4.7 / 4.6
		"claude-opus-4-8", "claude-opus-4-8-thinking", "claude-opus-4-8-max",
		"claude-opus-4-7", "claude-opus-4-7-thinking", "claude-opus-4-7-max",
		"claude-opus-4-6", "claude-opus-4-6-thinking", "claude-opus-4-6-max",
		"claude-sonnet-4-6", "claude-sonnet-4-6-thinking",
		// 4.5 / 4 代
		"claude-opus-4-5-20251101", "claude-opus-4-5-20251101-thinking",
		"claude-sonnet-4-5-20250929", "claude-sonnet-4-5-20250929-thinking",
		"claude-haiku-4-5-20251001",
		"claude-opus-4-1-20250805", "claude-sonnet-4-20250514",
		// 3.x 现役
		"claude-3-7-sonnet-20250219", "claude-3-5-sonnet-20241022", "claude-3-5-haiku-20241022",
	},
	// OpenRouter（20）：聚合平台，无官方清单——现役主流模型的 vendor/model 名
	20: {
		"anthropic/claude-opus-4.8", "anthropic/claude-opus-4.6", "anthropic/claude-sonnet-4.6", "anthropic/claude-sonnet-4.5", "anthropic/claude-haiku-4.5", "anthropic/claude-3.7-sonnet",
		"openai/gpt-5.2", "openai/gpt-5.1", "openai/gpt-5", "openai/gpt-4.1", "openai/gpt-4o", "openai/o3", "openai/o4-mini",
		"google/gemini-2.5-pro", "google/gemini-2.5-flash", "google/gemini-3-pro-preview",
		"x-ai/grok-4.5", "deepseek/deepseek-chat", "z-ai/glm-4.6",
	},
	// Gemini（24）：gemini-4 到 2.5 现役（gemma/imagen/veo 不入白名单）
	24: {
		// Gemini 4
		"gemini-4-argon", "gemini-4-carbon",
		// 3.8 / 3.7 / 3.6 / 3.5 Flash
		"gemini-3.8-flash", "gemini-3.7-flash", "gemini-3.6-flash", "gemini-3.5-flash", "gemini-3.5-flash-lite",
		// 3.1
		"gemini-3.1-pro-preview", "gemini-3.1-pro-preview-customtools", "gemini-3.1-flash-lite", "gemini-3.1-flash-lite-preview", "gemini-3.1-flash-image", "gemini-3.1-flash-image-preview",
		// 3
		"gemini-3-flash", "gemini-3-flash-preview", "gemini-3-pro-preview", "gemini-3-pro-image", "gemini-3-pro-image-preview",
		// 2.5
		"gemini-2.5-pro", "gemini-2.5-flash", "gemini-2.5-flash-lite", "gemini-2.5-flash-image", "gemini-2.5-flash-thinking",
		// latest 别名
		"gemini-flash-latest", "gemini-flash-lite-latest", "gemini-pro-latest",
	},
	// Zhipu GLM（26）：glm-5 系到 glm-4 现役（chatglm 旧名与 cogview/cogvideo 不收）
	26: {
		// GLM 5
		"glm-5", "glm-5-turbo", "glm-5.1", "glm-5.2", "glm-5.3", "glm-5.3-flash",
		// GLM 4.7 / 4.6 / 4.5
		"glm-4.7", "glm-4.7-flash", "glm-4.7-flashx", "glm-4.6", "glm-4.6v",
		"glm-4.5", "glm-4.5-air", "glm-4.5-flash", "glm-4.5-x",
		// GLM 4 现役
		"glm-4-plus", "glm-4-air", "glm-4-flash", "glm-4v", "glm-4v-plus", "glm-4-alltools",
	},
	// AWS（33）：new-api awsModelIDMap 的键（站点能映射成 Bedrock ID 的名字）
	// + Nova 全系；fable/5 系未进 new-api 映射表，不种
	33: {
		"claude-opus-4-8", "claude-opus-4-7", "claude-opus-4-6", "claude-sonnet-4-6",
		"claude-opus-4-5-20251101", "claude-sonnet-4-5-20250929", "claude-haiku-4-5-20251001",
		"claude-opus-4-1-20250805", "claude-sonnet-4-20250514", "claude-opus-4-20250514",
		"claude-3-7-sonnet-20250219", "claude-3-5-sonnet-20241022", "claude-3-5-haiku-20241022",
		"nova-micro-v1:0", "nova-lite-v1:0", "nova-pro-v1:0", "nova-premier-v1:0",
		"nova-canvas-v1:0", "nova-reel-v1:0", "nova-reel-v1:1", "nova-sonic-v1:0",
	},
	// VertexAI（41）：vertex claudeModelMap 键（现役）+ Gemini 现役（同名透传）
	41: {
		"claude-opus-4-8", "claude-opus-4-7", "claude-opus-4-6", "claude-sonnet-4-6",
		"claude-opus-4-5-20251101", "claude-sonnet-4-5-20250929", "claude-haiku-4-5-20251001",
		"claude-opus-4-1-20250805", "claude-sonnet-4-20250514",
		"claude-3-7-sonnet-20250219", "claude-3-5-sonnet-20241022",
		"gemini-4-argon", "gemini-4-carbon",
		"gemini-3.8-flash", "gemini-3.7-flash", "gemini-3.6-flash", "gemini-3.5-flash", "gemini-3.5-flash-lite",
		"gemini-3.1-pro-preview", "gemini-3.1-pro-preview-customtools", "gemini-3.1-flash-lite", "gemini-3.1-flash-lite-preview", "gemini-3.1-flash-image", "gemini-3.1-flash-image-preview",
		"gemini-3-flash", "gemini-3-flash-preview", "gemini-3-pro-preview", "gemini-3-pro-image", "gemini-3-pro-image-preview",
		"gemini-2.5-pro", "gemini-2.5-flash", "gemini-2.5-flash-lite", "gemini-2.5-flash-image", "gemini-2.5-flash-thinking",
		"gemini-flash-latest", "gemini-flash-lite-latest", "gemini-pro-latest",
	},
}

func _1797400000000NasubTypeModelsSeed(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		for _, t := range models.AllowedChannelTypes {
			names, ok := typeModelsSeed[t]
			if !ok || len(names) == 0 {
				continue // 种子没覆盖的类型保持「未配置 = 不限」
			}
			// insert-if-absent（gorm 插入：raw SQL 不写 deleted_at，行会被
			// 软删过滤静默吞掉）：该类型已有配置（页面先行配置过/上一次
			// 部分失败后管理员改过）则原样保留——种子是初始默认，不是同步源
			var have int64
			if err := tx.Model(&models.TypeModels{}).Where("channel_type = ?", t).Count(&have).Error; err != nil {
				return err
			}
			if have > 0 {
				continue
			}
			row := models.TypeModels{ChannelType: t, Models: strings.Join(names, ",")}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
