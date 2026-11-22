/**
 * new-api 渠道类型目录（供应商选择器数据）。
 *
 * 名称与 new-api 的 CHANNEL_TYPES 一一对应
 * （new-api-main/web/src/features/channels/constants.ts），分类沿用其
 * 供应商选择器的分组；deprecated 标记 new-api 创建时隐藏/已废弃的类型，
 * 选择器不展示它们。
 */
export interface NasubChannelType {
  id: number
  name: string
  category: 'builtin' | 'gateway' | 'custom' | 'plugin'
  deprecated?: boolean
}

export const CHANNEL_TYPE_CATALOG: NasubChannelType[] = [
  { id: 1, name: 'OpenAI', category: 'builtin' },
  { id: 2, name: 'MjProxy', category: 'builtin' },
  { id: 3, name: 'Azure', category: 'builtin' },
  { id: 4, name: 'Ollama', category: 'builtin' },
  { id: 5, name: 'MjProxyPlus', category: 'builtin' },
  { id: 7, name: 'OhMyGPT', category: 'builtin', deprecated: true },
  { id: 8, name: 'Custom', category: 'custom', deprecated: true },
  { id: 14, name: 'Anthropic', category: 'builtin' },
  { id: 15, name: 'Baidu', category: 'builtin' },
  { id: 16, name: 'Zhipu', category: 'builtin', deprecated: true },
  { id: 17, name: 'Ali', category: 'builtin' },
  { id: 18, name: 'Xunfei', category: 'builtin' },
  { id: 19, name: '360', category: 'builtin' },
  { id: 20, name: 'OpenRouter', category: 'builtin' },
  { id: 22, name: 'FastGPT', category: 'builtin' },
  { id: 23, name: 'Tencent', category: 'builtin' },
  { id: 24, name: 'Gemini', category: 'builtin' },
  { id: 25, name: 'Moonshot', category: 'builtin' },
  { id: 26, name: 'Zhipu GLM', category: 'builtin' },
  { id: 27, name: 'Perplexity', category: 'builtin' },
  { id: 31, name: 'LingYiWanWu', category: 'builtin' },
  { id: 33, name: 'AWS', category: 'builtin' },
  { id: 34, name: 'Cohere', category: 'builtin' },
  { id: 35, name: 'MiniMax', category: 'builtin' },
  { id: 36, name: 'SunoAPI', category: 'builtin' },
  { id: 37, name: 'Dify', category: 'builtin' },
  { id: 38, name: 'Jina', category: 'builtin' },
  { id: 39, name: 'Cloudflare', category: 'builtin' },
  { id: 40, name: 'SiliconFlow', category: 'builtin' },
  { id: 41, name: 'Vertex AI', category: 'builtin' },
  { id: 42, name: 'Mistral', category: 'builtin' },
  { id: 43, name: 'DeepSeek', category: 'builtin' },
  { id: 44, name: 'MokaAI', category: 'builtin' },
  { id: 45, name: 'VolcEngine', category: 'builtin' },
  { id: 46, name: 'Baidu V2', category: 'builtin' },
  { id: 47, name: 'Xinference', category: 'builtin' },
  { id: 48, name: 'xAI', category: 'builtin' },
  { id: 49, name: 'Coze', category: 'builtin' },
  { id: 50, name: 'Kling', category: 'builtin' },
  { id: 51, name: 'Jimeng', category: 'builtin' },
  { id: 52, name: 'Vidu', category: 'builtin' },
  { id: 53, name: 'Submodel', category: 'builtin' },
  { id: 54, name: 'Doubao', category: 'builtin' },
  { id: 55, name: 'Sora', category: 'builtin' },
  { id: 56, name: 'Replicate', category: 'builtin' },
  { id: 57, name: 'ChatGPT Subscription (Codex)', category: 'builtin' },
  { id: 58, name: 'Advanced Custom', category: 'custom' },
  { id: 59, name: 'Sub2API', category: 'gateway' },
  { id: 60, name: 'New API', category: 'gateway' },
  { id: 61, name: 'Task Plugin', category: 'plugin' },
  { id: 62, name: 'vLLM', category: 'builtin' },
  { id: 63, name: 'SGLang', category: 'builtin' }
]

/** id → 目录项；未收录的类型（new-api 新增/自定义号）也能显示编号。 */
const BY_ID = new Map(CHANNEL_TYPE_CATALOG.map(t => [t.id, t]))

export function channelTypeOf(id: number): NasubChannelType {
  return BY_ID.get(id) ?? { id, name: `Type ${id}`, category: 'custom' }
}
