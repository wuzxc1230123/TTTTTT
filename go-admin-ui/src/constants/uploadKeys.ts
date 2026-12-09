/**
 * 上传密钥的纯逻辑（自旧上号页的 channelKeyMode.ts 移植精简）：密钥扫描
 * 去重与提交载荷组装；分类选中后按 new-api 类型码取对应的「上传模板」
 * （格式说明 / 专属占位 / 段数校验 / JSON 凭据上传）。组件只做渲染，
 * 判断都在这里——可单测、可复用。
 */

/** 上传模式：single 整段一把（多行仅当 JSON 凭据），batch 逐行拆。 */
export type UploadMode = 'single' | 'batch'

/** 一次批量上传的行数上限（与后端 SupplyKeyMaxLines 同口径）。 */
export const UPLOAD_KEY_LINES_MAX = 50

/** RPM 快捷值档位（对齐 tokenrio 上传页）：「启用 RPM 保护」开启后的快速填入。 */
export const RPM_QUICK_VALUES = [60, 300, 1000, 5000, 10000]

/**
 * 一个分类的上传模板：随选中分类展示的密钥格式口径（typeCode 与 new-api
 * 渠道类型码同源）。hintKey 是 nasub.uploadKeys.typeHints.* 下的 i18n 键
 * 后缀（空 = 无专属说明，只给通用提示）；placeholder 是密钥框的格式示例
 * 占位（语言中性的密钥样子，不走 i18n）；segments 是每行密钥按 | 拆的
 * 段数（0 = 不做段数校验，Azure 三段式 / AWS 两段才校验）；jsonUpload
 * 支持文件上传区把 JSON 凭据整段读进密钥框（Vertex 服务账号）。
 */
export interface UploadTypeTemplate {
  hintKey: string
  placeholderSingle: string
  placeholderBatch: string
  segments: number
  jsonUpload: boolean
}

const GENERIC_TEMPLATE: UploadTypeTemplate = {
  hintKey: '', placeholderSingle: '', placeholderBatch: '', segments: 0, jsonUpload: false
}

/** 类型码 → 上传模板（与后端渠道目录的 typeCode 对齐，未知类型走通用模板）。 */
const TYPE_TEMPLATES: Record<number, UploadTypeTemplate> = {
  // OpenAI
  1: {
    hintKey: 'openai',
    placeholderSingle: 'sk-...',
    placeholderBatch: 'sk-xxx1\nsk-xxx2',
    segments: 0, jsonUpload: false
  },
  // Azure：三段式「资源名|密钥|API 版本」
  3: {
    hintKey: 'azure',
    placeholderSingle: 'myres-xxx|ApiKey|2025-04-01-preview',
    placeholderBatch: 'res-a|key1|2025-04-01-preview\nres-b|key2|2025-04-01-preview',
    segments: 3, jsonUpload: false
  },
  // Anthropic
  14: {
    hintKey: 'anthropic',
    placeholderSingle: 'sk-ant-...',
    placeholderBatch: 'sk-ant-xxx1\nsk-ant-xxx2',
    segments: 0, jsonUpload: false
  },
  // OpenRouter
  20: {
    hintKey: 'openrouter',
    placeholderSingle: 'sk-or-v1-...',
    placeholderBatch: 'sk-or-v1-xxx1\nsk-or-v1-xxx2',
    segments: 0, jsonUpload: false
  },
  // Gemini（AI Studio）
  24: {
    hintKey: 'gemini',
    placeholderSingle: 'AIza...',
    placeholderBatch: 'AIza-xxx1\nAIza-xxx2',
    segments: 0, jsonUpload: false
  },
  // AWS（Bedrock）：两段「AccessKeyId|SecretAccessKey」
  33: {
    hintKey: 'aws',
    placeholderSingle: 'AKIAxxx|SecretKey',
    placeholderBatch: 'AKIAxxx1|secret1\nAKIAxxx2|secret2',
    segments: 2, jsonUpload: false
  },
  // Vertex AI：JSON 服务账号整段，或 AIza API 密钥
  41: {
    hintKey: 'vertex',
    placeholderSingle: '{ "type": "service_account", ... } or AIza...',
    placeholderBatch: 'AIza-xxx1\nAIza-xxx2',
    segments: 0, jsonUpload: true
  }
}

/** 取一个分类的上传模板；未知类型码走通用模板（通用占位，无格式校验）。 */
export function typeTemplateOf(typeCode: number): UploadTypeTemplate {
  return TYPE_TEMPLATES[typeCode] ?? GENERIC_TEMPLATE
}

/** 分类卡片头像的品牌色（纯视觉，与推送语义无关；未知类型码回退 undefined
 * 由组件走主色）。键 = new-api 类型码。 */
export const TYPE_ACCENTS: Record<number, string> = {
  1: '#10a37f', // OpenAI
  3: '#0078d4', // Azure
  14: '#d97757', // Anthropic
  20: '#8b5cf6', // OpenRouter
  24: '#1a73e8', // Gemini
  33: '#ff9900', // AWS
  41: '#3367d6' // Vertex AI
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
  rpm?: number
  condition?: string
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
  rpm?: number
  condition?: string
  remark?: string
}): UploadPayload {
  return {
    channelType: input.channelType,
    label: (input.label ?? '').trim(),
    mode: input.mode,
    key: input.key,
    ...(input.group !== undefined ? { group: input.group } : {}),
    ...(input.models !== undefined ? { models: input.models } : {}),
    ...(input.rpm !== undefined ? { rpm: input.rpm } : {}),
    ...(input.condition !== undefined ? { condition: input.condition.trim() } : {}),
    ...(input.remark !== undefined ? { remark: input.remark.trim() } : {}),
    requestId: input.requestId
  }
}
