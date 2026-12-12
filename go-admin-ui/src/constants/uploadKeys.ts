/**
 * 上传密钥的纯逻辑：密钥扫描去重与提交载荷组装；分类选中后按目录 value
 * 取对应的「上传模板」（格式说明 / 专属占位 / 逐行校验 / JSON 凭据上传）。
 * 组件只做渲染，判断都在这里——可单测、可复用。
 */

/** 上传模式：single 整段一把（多行仅当 JSON 凭据），batch 逐行拆。 */
export type UploadMode = 'single' | 'batch'

/** 一次批量上传的行数上限（与后端 SupplyKeyMaxLines 同口径）。 */
export const UPLOAD_KEY_LINES_MAX = 50

/** TPM 快捷值档位（对齐 tokenrio 上传页）：速率保护开启后的快速填入。 */
export const TPM_QUICK_VALUES = [100000, 600000, 1000000, 50000000, 100000000]

/** RPM 快捷值档位（对齐 tokenrio「启用 RPM 保护」块：默认 60 起步）。 */
export const RPM_QUICK_VALUES = [60, 300, 1000, 5000, 10000]

/** Vertex 分类（部署地区 + 服务账号 JSON 双格式口径）。 */
export const VERTEX_VALUES = ['vertexai', 'vertexai_claude'] as const

/** 报告目录 value 是否是 Vertex 分类（上传页出部署地区与服务账号上传区）。 */
export function isVertexValue(value: string): boolean {
  return (VERTEX_VALUES as readonly string[]).includes(value)
}

/** 服务账号上传约束（tokenrio 口径）：单文件 ≤64KB，一次最多 200 个。 */
export const SERVICE_ACCOUNT_MAX_BYTES = 64 * 1024
export const SERVICE_ACCOUNT_MAX_FILES = 200

/**
 * 部署地区配置：默认区域 + 模型专用区域（tokenrio「部署地区」卡）。
 * 无专用行时上送纯区域字符串；有行时上送 JSON（保插入序，default 在前）
 * ——与站点侧 new-api vertex 适配器 GetModelRegion(other, model) 同口径。
 */
export interface RegionRow {
  model: string
  region: string
}

/** 组装部署地区上送值：空专用行 = 纯字符串；有专用行 = JSON（default 在前）。 */
export function buildRegionConfig(defaultRegion: string, rows: RegionRow[]): string {
  const fallback = (defaultRegion ?? '').trim() || 'global'
  const valid = rows
    .map(r => ({ model: r.model.trim(), region: r.region.trim() }))
    .filter(r => r.model !== '' && r.region !== '')
  if (valid.length === 0) return fallback
  const obj: Record<string, string> = { default: fallback }
  for (const r of valid) obj[r.model] = r.region
  return JSON.stringify(obj)
}

/** 部署地区下拉的常用候选（GCP 常用区域 + global 兜底）：默认区域与模型
 * 专用行的区域下拉共用；allow-create 兜底冷门区域。 */
export const VERTEX_REGION_OPTIONS = [
  'global',
  'us-central1', 'us-east1', 'us-east4', 'us-west1', 'us-west4',
  'northamerica-northeast1', 'northamerica-south1',
  'southamerica-east1',
  'europe-west1', 'europe-west2', 'europe-west3', 'europe-west4', 'europe-north1',
  'asia-east1', 'asia-east2', 'asia-northeast1', 'asia-northeast3',
  'asia-south1', 'asia-southeast1',
  'australia-southeast1', 'australia-southeast2'
] as const

/**
 * 分类卡元数据（扁平一级：上传页卡片 = 渠道分类目录行本身，一 value 一卡，
 * 不再做品牌归组）：卡片展示目录显示名（upload-options 的 name）+ 副标题
 * + 品牌色圆角方块头像。未在映射表里的目录 value（管理员新加的分类）兜底
 * ——头像走主色回退、无副标题。
 */
export interface UploadCategoryMeta {
  /** 副标题 i18n 键后缀：nasub.uploadKeys.categorySubtitles.{subtitleKey}（空 = 无副标题） */
  subtitleKey: string
  /** 品牌色（纯视觉，与推送语义无关） */
  accent: string
}

export const CATEGORY_META: Record<string, UploadCategoryMeta> = {
  anthropic: { subtitleKey: 'anthropic', accent: '#d97757' },
  openai: { subtitleKey: 'openai', accent: '#10a37f' },
  ai_studio: { subtitleKey: 'ai_studio', accent: '#1a73e8' },
  awsb: { subtitleKey: 'awsb', accent: '#ff9900' },
  awsb_proxy: { subtitleKey: 'awsb_proxy', accent: '#ff9900' },
  azure: { subtitleKey: 'azure', accent: '#0078d4' },
  azure_claude: { subtitleKey: 'azure_claude', accent: '#0078d4' },
  vertexai: { subtitleKey: 'vertexai', accent: '#1a73e8' },
  vertexai_claude: { subtitleKey: 'vertexai_claude', accent: '#1a73e8' },
  openrouter: { subtitleKey: 'openrouter', accent: '#8b5cf6' },
  openrouter_claude: { subtitleKey: 'openrouter_claude', accent: '#8b5cf6' },
  openrouter_gemini: { subtitleKey: 'openrouter_gemini', accent: '#8b5cf6' }
}

/** 分类卡元数据：未知 value 兜底（无副标题、主色头像）。 */
export function categoryMetaOf(value: string): UploadCategoryMeta {
  return CATEGORY_META[value] ?? { subtitleKey: '', accent: '' }
}

/** AWS 三种密钥形式；带地址的形式使用独立的 Base URL 校验。 */
export type AwsbFormat = 'aksk' | 'absk' | 'baseurl'

export const AWSB_FORMAT_SEGMENTS: Record<AwsbFormat, number> = { aksk: 2, absk: 1, baseurl: 0 }

export const AWSB_PLACEHOLDERS: Record<AwsbFormat, string> = {
  aksk: 'AKIAxxx|SecretKey',
  absk: 'ABSKxxx',
  baseurl: 'sk-ant-xxx https://bedrock-mantle.us-east-1.api.aws'
}

export const AWSB_BATCH_PLACEHOLDERS: Record<AwsbFormat, string> = {
  aksk: 'AKIAxxx1|secret1\nAKIAxxx2|secret2',
  absk: 'ABSKxxx1\nABSKxxx2',
  baseurl: 'sk-ant-xxx1 https://bedrock-mantle.us-east-1.api.aws\nsk-ant-xxx2 https://bedrock-runtime.eu-west-3.amazonaws.com'
}

/**
 * 一个分类的上传模板：随选中分类展示的密钥格式口径（文案对齐 tokenrio
 * 上传页）。hintKey 是 nasub.uploadKeys.typeHints.* 下的 i18n 键后缀（空 =
 * 无专属说明，只给通用提示）；placeholder 是密钥框的格式示例占位（语言中
 * 性的密钥样子，不走 i18n）；segments 是每行密钥按 | 拆的段数（0 = 不做段
 * 数校验，Azure 三段式才校验）；jsonUpload 支持文件上传区把 JSON 凭据整段
 * 读进密钥框（Vertex 服务账号）；proxyLine 为 true 时逐行校验
 * 「APIKey<空格|逗号>BaseURL」并限 AWS 官方地址（awsb_proxy，与后端白名单
 * 同口径）。
 */
export interface UploadTypeTemplate {
  hintKey: string
  placeholderSingle: string
  placeholderBatch: string
  segments: number
  jsonUpload: boolean
  proxyLine: boolean
}

const GENERIC_TEMPLATE: UploadTypeTemplate = {
  hintKey: '', placeholderSingle: '', placeholderBatch: '', segments: 0, jsonUpload: false, proxyLine: false
}

/** 目录 value → 上传模板（与迁移种子的目录 value 对齐）。 */
const VALUE_TEMPLATES: Record<string, UploadTypeTemplate> = {
  anthropic: {
    hintKey: 'anthropic',
    placeholderSingle: 'sk-ant-xxx',
    placeholderBatch: 'sk-ant-xxx1\nsk-ant-xxx2',
    segments: 0, jsonUpload: false, proxyLine: false
  },
  openai: {
    hintKey: 'openai',
    placeholderSingle: 'sk-xxx',
    placeholderBatch: 'sk-xxx1\nsk-xxx2',
    segments: 0, jsonUpload: false, proxyLine: false
  },
  // Google AI Studio：Gemini API Key 走官方地址
  ai_studio: {
    hintKey: 'ai_studio',
    placeholderSingle: 'AIza-xxx',
    placeholderBatch: 'AIza-xxx1\nAIza-xxx2',
    segments: 0, jsonUpload: false, proxyLine: false
  },
  // AWS Bedrock：AK/SK 两段或单段 Bedrock API Key（二选一不混传；未知 value
  // 按类型码回落时的通用口径）
  awsb: {
    hintKey: 'awsb',
    placeholderSingle: 'AKIAxxx|SecretKey',
    placeholderBatch: 'AKIAxxx1|secret1\nAKIAxxx2|secret2',
    segments: 0, jsonUpload: false, proxyLine: false
  },
  // Claude 代理 (api.aws)·新版：同一行「APIKey<空格|逗号>BaseURL」
  awsb_proxy: {
    hintKey: 'awsb_proxy',
    placeholderSingle: 'sk-ant-xxx https://bedrock-mantle.us-east-1.api.aws',
    placeholderBatch: 'sk-ant-xxx1 https://bedrock-mantle.us-east-1.api.aws\nsk-ant-xxx2,https://bedrock-runtime.eu-west-3.amazonaws.com',
    segments: 0, jsonUpload: false, proxyLine: true
  },
  // Azure OpenAI·GPT：三段式，第一段可为资源名 / 后台地址 / 地区
  azure: {
    hintKey: 'azure',
    placeholderSingle: 'myres-xxx|ApiKey|2025-04-01-preview',
    placeholderBatch: 'res-a|key1|2025-04-01-preview\nres-b|key2|2025-04-01-preview',
    segments: 3, jsonUpload: false, proxyLine: false
  },
  // Azure Claude：三段式，地址由系统拼接 .services.ai.azure.com/anthropic
  azure_claude: {
    hintKey: 'azure_claude',
    placeholderSingle: 'myres-xxx|ApiKey|2025-04-01-preview',
    placeholderBatch: 'res-a|key1|2025-04-01-preview\nres-b|key2|2025-04-01-preview',
    segments: 3, jsonUpload: false, proxyLine: false
  },
  // Vertex AI Gemini：JSON 服务账号压成一行（一行一个），或纯 Vertex API Key
  vertexai: {
    hintKey: 'vertexai',
    placeholderSingle: '{ "type": "service_account", ... } or AIza...',
    placeholderBatch: '{"project_id":...}\\n{"project_id":...}\\nAIza-xxx1',
    segments: 0, jsonUpload: true, proxyLine: false
  },
  // Vertex AI Claude：Key 格式同 Vertex AI Gemini
  vertexai_claude: {
    hintKey: 'vertexai_claude',
    placeholderSingle: '{ "type": "service_account", ... } or AIza...',
    placeholderBatch: '{"project_id":...}\\n{"project_id":...}\\nAIza-xxx1',
    segments: 0, jsonUpload: true, proxyLine: false
  },
  openrouter: {
    hintKey: 'openrouter',
    placeholderSingle: 'sk-or-v1-xxx',
    placeholderBatch: 'sk-or-v1-xxx1\nsk-or-v1-xxx2',
    segments: 0, jsonUpload: false, proxyLine: false
  },
  // OpenRouter Claude / Gemini：入口同 openrouter（sk-or-v1- 密钥、官方地
  // 址），分类拆分只为模型家族各自的名单与规则行
  openrouter_claude: {
    hintKey: 'openrouter_claude',
    placeholderSingle: 'sk-or-v1-xxx',
    placeholderBatch: 'sk-or-v1-xxx1\nsk-or-v1-xxx2',
    segments: 0, jsonUpload: false, proxyLine: false
  },
  openrouter_gemini: {
    hintKey: 'openrouter_gemini',
    placeholderSingle: 'sk-or-v1-xxx',
    placeholderBatch: 'sk-or-v1-xxx1\nsk-or-v1-xxx2',
    segments: 0, jsonUpload: false, proxyLine: false
  }
}

/** 取一个分类的上传模板：按目录 value 命中，未收录的 value（管理员自建
 * 分类）走通用模板——新分类要家族格式就在 VALUE_TEMPLATES 补一行。 */
export function typeTemplateOf(value: string): UploadTypeTemplate {
  return VALUE_TEMPLATES[value] ?? GENERIC_TEMPLATE
}

/** 段数校验结果：bad 是格式不符的行数，firstBad 是首个坏行的行号（1 起，
 * 0 = 无）。JSON 凭据行（{ 或 [ 开头）跳过——整段是一把，不按行拆。 */
export interface KeySegmentCheck {
  bad: number
  firstBad: number
}

/** 按模板段数逐行校验密钥：段数对不上或任一段空白即坏行。 */
export function checkKeySegments(segments: number, keys: string[]): KeySegmentCheck {
  if (!segments) return { bad: 0, firstBad: 0 }
  let bad = 0
  let firstBad = 0
  keys.forEach((line, i) => {
    if (line.startsWith('{') || line.startsWith('[')) return
    const parts = line.split('|')
    if (parts.length !== segments || parts.some(part => part.trim() === '')) {
      bad += 1
      if (firstBad === 0) firstBad = i + 1
    }
  })
  return { bad, firstBad }
}

/** awsb_proxy 的 Base URL 白名单（与后端 awsbProxyBaseURLRE 同口径）：仅
 * AWS 官方地址三种格式。 */
const AWSB_PROXY_BASE_URL_RE = /^(?:https:\/\/(?:bedrock-mantle|aws-external-anthropic)\.[a-z0-9-]+\.api\.aws|https:\/\/bedrock-runtime\.[a-z0-9-]+\.amazonaws\.com)\/?$/

/** awsb_proxy 逐行校验：每行须拆成「密钥 + Base URL」两段（空格/逗号分
 * 隔），Base URL 限官方地址。 */
export function checkProxyLines(keys: string[]): KeySegmentCheck {
  let bad = 0
  let firstBad = 0
  keys.forEach((line, i) => {
    const parts = line.split(/[\s,]+/).filter(Boolean)
    const ok = parts.length === 2 && AWSB_PROXY_BASE_URL_RE.test(parts[1])
    if (!ok) {
      bad += 1
      if (firstBad === 0) firstBad = i + 1
    }
  })
  return { bad, firstBad }
}

export interface KeyScan {
  /** 去重后的密钥行（保序） */
  keys: string[]
  /** 非空行总数 */
  count: number
  /** 被去重掉的行数 */
  deduped: number
}

/** 扫描密钥文本：逐行 trim、去空行、保序去重。 */
export function scanKeys(raw: string): KeyScan {
  const lines = (raw ?? '').split(/\r?\n/).map(s => s.trim()).filter(Boolean)
  const seen = new Set<string>()
  const keys: string[] = []
  for (const line of lines) {
    if (!seen.has(line)) {
      seen.add(line)
      keys.push(line)
    }
  }
  return { keys, count: lines.length, deduped: lines.length - keys.length }
}

/** 幂等键：crypto.randomUUID 优先，不可用时退「req-时间戳-随机」。 */
export function nextRequestId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  return `req-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`
}

export interface UploadPayload {
  channelType: string
  label: string
  mode: UploadMode
  key: string
  requestId: string
  group?: string
  models?: string[]
  tpm?: number
  rpm?: number
  region?: string
  proxy?: string
  remark?: string
}

/** 组装上传载荷：与后端 SupplyKeyCreateReq 一一对应。 */
export function buildUploadPayload(input: {
  channelType: string
  label: string
  mode: UploadMode
  key: string
  requestId: string
  group?: string
  models?: string[]
  tpm?: number
  rpm?: number
  region?: string
  proxy?: string
  remark?: string
}): UploadPayload {
  return {
    channelType: input.channelType,
    label: (input.label ?? '').trim(),
    mode: input.mode,
    key: input.key,
    ...(input.group !== undefined ? { group: input.group } : {}),
    ...(input.models !== undefined ? { models: input.models } : {}),
    ...(input.tpm !== undefined ? { tpm: input.tpm } : {}),
    ...(input.rpm !== undefined ? { rpm: input.rpm } : {}),
    ...(input.region !== undefined ? { region: input.region } : {}),
    ...(input.proxy !== undefined && input.proxy.trim() !== '' ? { proxy: input.proxy.trim() } : {}),
    ...(input.remark !== undefined ? { remark: input.remark.trim() } : {}),
    requestId: input.requestId
  }
}
