/**
 * 供应商 schema 注册表（模板/上号两处动态表单的唯一数据源）。
 *
 * 目录与 go-admin 的 models.AllowedChannelTypes 白名单一一对应：大厂官方
 * 渠道（国外 + 智谱）；字段浓缩自 new-api 各类型的渠道配置。模板表单按
 * baseUrlInChannel 决定地址是否在模板层出现（Azure 的 endpoint 逐资源
 * 不同，随密钥走上号层）；上号表单按 fields 渲染密钥及与其绑定的类型
 * 附加配置（other/settings/organization/base_url），提交时按 target 组装
 * extra。增删供应商只改这份注册表（后端同步改白名单）。
 */
import type { JsonFieldRef } from '@/composables/jsonFieldGuard'

export type ProviderCategory = 'overseas' | 'domestic'

export interface ProviderFieldOption {
  value: string
  /** i18n 键（nasub.channels.tf.*） */
  labelKey?: string
  /** 技术名词直出，如 invoke_model / mantle */
  label?: string
}

export interface ProviderField {
  /** form model 键 */
  key: string
  /** buildPayload 落点：other / settings / openai_organization */
  target: 'other' | 'settings' | 'organization' | 'base_url'
  /** target=settings 时的键名，如 vertex_key_type */
  settingKey?: string
  widget: 'input' | 'radio' | 'switch' | 'vertexRegion'
  /** i18n 键（nasub.channels.tf.*） */
  labelKey: string
  placeholderKey?: string
  placeholder?: string
  /** i18n 键：字段下方的说明行（无则不渲染） */
  hintKey?: string
  required?: boolean
  options?: ProviderFieldOption[]
  /** 条件显隐：model[visibleWhen.key] === visibleWhen.equals 才渲染 */
  visibleWhen?: { key: string; equals: string }
}

/** AWS 的密钥形态（配置区胶囊二选一，切换提示/占位/校验） */
export interface ProviderKeyMode {
  /** 形态标识（随提交 key_mode 下发） */
  key: string
  /** 胶囊文案 i18n 键 */
  labelKey: string
  /** 说明文案 i18n 键 */
  hintKey: string
  placeholderSingle: string
  placeholderMulti: string
  /** 'openai' = 只数行；'awsClaudeProxy' = 密钥,BaseURL 逐行校验 */
  validator: 'openai' | 'awsClaudeProxy'
}

export interface NasubChannelType {
  id: number
  name: string
  category: ProviderCategory
  /** 地址随密钥走上号层（仅 Azure：endpoint 逐资源不同且与 API 版本一起
   *  编进三段式密钥的第一/第三段），模板层不再出现 */
  baseUrlInChannel?: boolean
  /** 上号表单的动态字段（密钥 + 与密钥绑定的类型附加配置） */
  fields: ProviderField[]
  /** 密钥格式提示 i18n 键（渲染在右上类型提示框，密钥输入处不重复出现） */
  keyHintKey?: string
  /** 密钥输入占位（单个上传）：类型专属格式示例，空 = 通用占位 */
  keyPlaceholderSingle?: string
  /** 密钥输入占位（批量/聚合）：一行一把的多行示例，\n 换行 */
  keyPlaceholderMulti?: string
  /** 密钥实时校验器（上号页逐行统计+报错；'azure' = 三段式
   *  资源段|密钥|API版本，'openai' = 只数行不限格式） */
  keyValidator?: 'azure' | 'openai'
  /** 密钥形态清单（AWS：Bedrock 密钥 / Claude 代理 api.aws，配置区胶囊
   *  二选一）；有此项时提示/占位/校验随所选形态切换，顶层字段不生效 */
  keyModes?: ProviderKeyMode[]
  /** 密钥支持文件上传（Vertex 的服务账号 JSON）：accept 值 */
  keyUploadAccept?: string
  /** 条件满足时只支持单个添加（Vertex API 密钥模式） */
  singleOnlyWhen?: { key: string; equals: string }
  /** 条件满足时密钥输入为单行（Vertex API 密钥模式） */
  keySingleLineWhen?: { key: string; equals: string }
}

export const PROVIDER_CATEGORY_ORDER: ProviderCategory[] = ['overseas', 'domestic']

/** Vertex 部署区域的内置默认值（模板未配置区域基线时，「填入默认值」按钮用它）。 */
export const DEFAULT_VERTEX_REGION = '{"default":"global"}'

export const CHANNEL_TYPE_CATALOG: NasubChannelType[] = [
  {
    id: 1,
    name: 'OpenAI',
    category: 'overseas',
    // 对齐 tokenrio：OpenAI 上号只有密钥本身（sk-...，走官方地址），组织等
    // 附加配置不再作为表单字段
    fields: [],
    keyHintKey: 'nasub.channels.tf.openaiKeyHint',
    keyPlaceholderSingle: 'sk-...',
    keyPlaceholderMulti: 'sk-xxx1\nsk-xxx2',
    // 无格式校验：任意非空行都计「可上传」（openaiKeyStats 只数行）
    keyValidator: 'openai'
  },
  {
    id: 3,
    name: 'Azure',
    category: 'overseas',
    baseUrlInChannel: true,
    // 密钥是三段式「资源段|密钥|API版本」（资源段=资源名/完整地址/地区，
    // 后端 parseAzureKey 解析成渠道级 base_url，版本进 extra.other）——
    // 地址/版本/Responses 版本都不再是表单字段，全部随密钥走
    fields: [],
    keyHintKey: 'nasub.channels.tf.azureKeyHint',
    // 三段式密钥的占位示例（批量多行 / 单个单行），格式与后端 parseAzureKey 同一口径
    keyPlaceholderSingle: 'citoai-xxx|ApiKey|2025-04-01-preview',
    keyPlaceholderMulti: 'resource-a|key1|2025-04-01-preview\nresource-b|key2|2025-04-01-preview',
    keyValidator: 'azure'
  },
  {
    id: 14,
    name: 'Anthropic',
    category: 'overseas',
    // 对齐 tokenrio「官方 API」：只有密钥本身（sk-ant-...，走官方地址）
    fields: [],
    keyHintKey: 'nasub.channels.tf.anthropicKeyHint',
    keyPlaceholderSingle: 'sk-ant-...',
    keyPlaceholderMulti: 'sk-ant-xxx1\nsk-ant-xxx2',
    // 无格式校验：任意非空行都计「可上传」（openaiKeyStats 只数行）
    keyValidator: 'openai'
  },
  {
    id: 20,
    name: 'OpenRouter',
    category: 'overseas',
    // 对齐 tokenrio 默认分组：只有密钥本身（sk-or-v1-...，系统自动走官方地址）
    fields: [],
    keyHintKey: 'nasub.channels.tf.openrouterKeyHint',
    keyPlaceholderSingle: 'sk-or-v1-...',
    keyPlaceholderMulti: 'sk-or-v1-xxx1\nsk-or-v1-xxx2',
    // 无格式校验：任意非空行都计「可上传」（openaiKeyStats 只数行）
    keyValidator: 'openai'
  },
  {
    id: 24,
    name: 'Gemini',
    category: 'overseas',
    // 对齐 tokenrio「AI Studio · Gemini」：只有密钥本身（AIza...，走 Google
    // AI Studio 官方地址），URL 版本由 new-api 系统设置按模型下发
    fields: [],
    keyHintKey: 'nasub.channels.tf.geminiKeyHint',
    keyPlaceholderSingle: 'AIza...',
    keyPlaceholderMulti: 'AIza-xxx1\nAIza-xxx2',
    // 无格式校验：任意非空行都计「可上传」（openaiKeyStats 只数行）
    keyValidator: 'openai'
  },
  {
    id: 33,
    name: 'AWS',
    category: 'overseas',
    // 对齐 tokenrio：配置区胶囊二选一（Bedrock 密钥 / Claude 代理 api.aws），
    // 两枚 radios（密钥类型/调用方式）删除——Bedrock 两种格式系统探测，
    // Claude 代理形态密钥行自带 Base URL（后端 parseAwsClaudeProxyKey 拆解，
    // 白名单三个 AWS 官方地址），所选形态随提交 key_mode 下发
    fields: [],
    keyModes: [
      {
        key: 'bedrock',
        labelKey: 'nasub.channels.tf.awsBedrockLabel',
        hintKey: 'nasub.channels.tf.awsBedrockHint',
        placeholderSingle: 'AKIAxxx1|secret1',
        placeholderMulti: 'AKIAxxx1|secret1\nABSKxxx2',
        validator: 'openai'
      },
      {
        key: 'claudeProxy',
        labelKey: 'nasub.channels.tf.awsClaudeProxyLabel',
        hintKey: 'nasub.channels.tf.awsClaudeProxyHint',
        placeholderSingle: 'sk-ant-xxx1,https://a.api.aws',
        placeholderMulti: 'sk-ant-xxx1,https://a.api.aws\nsk-ant-xxx2,https://b.api.aws',
        validator: 'awsClaudeProxy'
      }
    ]
  },
  {
    id: 41,
    name: 'Vertex AI',
    category: 'overseas',
    fields: [
      {
        key: 'vertexKeyType',
        target: 'settings',
        settingKey: 'vertex_key_type',
        widget: 'radio',
        labelKey: 'nasub.channels.tf.vertexKeyType',
        required: true,
        options: [
          { value: 'json', labelKey: 'nasub.channels.tf.vertexJson' },
          { value: 'api_key', labelKey: 'nasub.channels.tf.vertexApiKey' }
        ]
      },
      {
        key: 'other',
        target: 'other',
        widget: 'vertexRegion',
        labelKey: 'nasub.channels.tf.vertexRegion',
        required: true
      }
    ],
    keyHintKey: 'nasub.channels.tf.vertexKeyHint',
    keyUploadAccept: '.json,application/json',
    singleOnlyWhen: { key: 'vertexKeyType', equals: 'api_key' },
    keySingleLineWhen: { key: 'vertexKeyType', equals: 'api_key' }
  }
]

/** id → 目录项；未收录的类型（存量旧渠道）也能显示编号。 */
const BY_ID = new Map(CHANNEL_TYPE_CATALOG.map(t => [t.id, t]))

export function channelTypeOf(id: number): NasubChannelType {
  return BY_ID.get(id) ?? { id, name: `Type ${id}`, category: 'overseas', fields: [] }
}

/** 按 schema 的 target 组装上号 extra：空值不送，settings 收集为一个 JSON 字符串。 */
export function buildExtra(fields: ProviderField[], model: Record<string, unknown>): Record<string, unknown> | undefined {
  const extra: Record<string, unknown> = {}
  const settings: Record<string, unknown> = {}
  const visible = (f: ProviderField) => !f.visibleWhen || model[f.visibleWhen.key] === f.visibleWhen.equals
  for (const f of fields) {
    if (!visible(f)) continue
    const v = model[f.key]
    const s = typeof v === 'string' ? v.trim() : v
    // 开关（settings 布尔）显式提交 false：否则「关掉开关再保存」会被跳过，
    // 远端永远保持 true——false 必须可表达。字符串空值仍跳过（留空=不动）。
    if (s === '' || s === undefined || s === null) continue
    if (s === false && !(f.widget === 'switch' && f.target === 'settings')) continue
    if (f.target === 'other') extra.other = s
    else if (f.target === 'organization') extra.openai_organization = s
    else if (f.target === 'base_url') extra.base_url = s
    else if (f.target === 'settings' && f.settingKey) settings[f.settingKey] = s
  }
  if (Object.keys(settings).length > 0) extra.settings = JSON.stringify(settings)
  return Object.keys(extra).length > 0 ? extra : undefined
}

/** 上号必填项是否齐了（含条件显隐字段）。 */
export function providerFieldsReady(fields: ProviderField[], model: Record<string, unknown>): boolean {
  const visible = (f: ProviderField) => !f.visibleWhen || model[f.visibleWhen.key] === f.visibleWhen.equals
  return fields.every(f => !f.required || !visible(f) || String(model[f.key] ?? '').trim() !== '')
}

/** 上号动态字段的初始 model（切换模板时重置用）。 */
export function blankProviderModel(fields: ProviderField[]): Record<string, unknown> {
  const model: Record<string, unknown> = {}
  for (const f of fields) model[f.key] = f.widget === 'switch' ? false : f.options ? f.options[0]?.value ?? '' : ''
  return model
}

/** 类型附加字段里的 JSON 编辑框在页面上的定位 id（编辑器的 data-json-field
 *  与保存闸门共用）。带上前缀：同一个表单里还有模型映射那类字段。 */
export const providerJsonFieldId = (key: string) => `pf:${key}`

/** 类型附加字段里渲染成 JSON 编辑框的那些（当前只有 Vertex 的部署区域），
 *  按保存闸门要的形状列出。reveal 由调用方按自己的布局补——上号页在右栏、
 *  修改弹窗在「路由与映射」Tab。 */
export function providerJsonFields(
  fields: ProviderField[],
  model: Record<string, unknown>,
  label: (labelKey: string) => string
): JsonFieldRef[] {
  return fields
    .filter(f => f.widget === 'vertexRegion' && (!f.visibleWhen || model[f.visibleWhen.key] === f.visibleWhen.equals))
    .map(f => ({
      field: providerJsonFieldId(f.key),
      value: String(model[f.key] ?? ''),
      name: label(f.labelKey),
      example: DEFAULT_VERTEX_REGION
    }))
}
