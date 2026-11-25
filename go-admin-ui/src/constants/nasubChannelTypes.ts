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
  widget: 'input' | 'radio' | 'switch'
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

export interface NasubChannelType {
  id: number
  name: string
  category: ProviderCategory
  /** 地址随密钥走上号层（仅 Azure：endpoint 逐资源不同），模板层不再出现 */
  baseUrlInChannel?: boolean
  /** 上号表单的动态字段（密钥 + 与密钥绑定的类型附加配置） */
  fields: ProviderField[]
  /** 密钥格式提示 i18n 键 */
  keyHintKey?: string
  /** 密钥支持文件上传（Vertex 的服务账号 JSON）：accept 值 */
  keyUploadAccept?: string
  /** 条件满足时只支持单个添加（Vertex API 密钥模式） */
  singleOnlyWhen?: { key: string; equals: string }
  /** 条件满足时密钥输入为单行（Vertex API 密钥模式） */
  keySingleLineWhen?: { key: string; equals: string }
}

export const PROVIDER_CATEGORY_ORDER: ProviderCategory[] = ['overseas', 'domestic']

export const CHANNEL_TYPE_CATALOG: NasubChannelType[] = [
  {
    id: 1,
    name: 'OpenAI',
    category: 'overseas',
    fields: [
      { key: 'organization', target: 'organization', widget: 'input', labelKey: 'nasub.channels.tf.openaiOrg', placeholder: 'org-...' }
    ]
  },
  {
    id: 3,
    name: 'Azure',
    category: 'overseas',
    baseUrlInChannel: true,
    fields: [
      { key: 'azureEndpoint', target: 'base_url', widget: 'input', labelKey: 'nasub.channels.tf.azureEndpoint', placeholder: 'https://docs-test-001.openai.azure.com', required: true },
      { key: 'other', target: 'other', widget: 'input', labelKey: 'nasub.channels.tf.azureVersion', placeholderKey: 'nasub.channels.tf.azureVersionPh', required: true },
      { key: 'azureResponses', target: 'settings', settingKey: 'azure_responses_version', widget: 'input', labelKey: 'nasub.channels.tf.azureResponses', placeholder: 'preview' }
    ]
  },
  {
    id: 14,
    name: 'Anthropic',
    category: 'overseas',
    fields: [],
    keyHintKey: 'nasub.channels.tf.anthropicKeyHint'
  },
  {
    id: 20,
    name: 'OpenRouter',
    category: 'overseas',
    fields: [
      { key: 'enterprise', target: 'settings', settingKey: 'openrouter_enterprise', widget: 'switch', labelKey: 'nasub.channels.tf.enterprise' }
    ]
  },
  {
    id: 24,
    name: 'Gemini',
    category: 'overseas',
    // 无附加字段：Gemini 的 URL 版本由 new-api 系统设置按模型下发
    // （geminiSettings.VersionSettings），渠道级版本无人消费
    fields: []
  },
  {
    id: 26,
    name: 'Zhipu GLM',
    category: 'domestic',
    fields: [],
    keyHintKey: 'nasub.channels.tf.zhipuKeyHint'
  },
  {
    id: 33,
    name: 'AWS',
    category: 'overseas',
    fields: [
      {
        key: 'awsKeyType',
        target: 'settings',
        settingKey: 'aws_key_type',
        widget: 'radio',
        labelKey: 'nasub.channels.tf.awsKeyType',
        required: true,
        options: [
          { value: 'ak_sk', labelKey: 'nasub.channels.tf.awsAkSk' },
          { value: 'api_key', labelKey: 'nasub.channels.tf.awsApiKey' }
        ]
      },
      {
        key: 'awsApiType',
        target: 'settings',
        settingKey: 'aws_api_type',
        widget: 'radio',
        labelKey: 'nasub.channels.tf.awsApiType',
        required: true,
        options: [
          { value: 'invoke_model', label: 'invoke_model' },
          { value: 'mantle', label: 'mantle' }
        ]
      }
    ],
    keyHintKey: 'nasub.channels.tf.awsKeyHint'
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
        key: 'vertexApiVersion',
        target: 'settings',
        settingKey: 'vertex_api_version',
        widget: 'radio',
        labelKey: 'nasub.channels.tf.vertexApiVersion',
        hintKey: 'nasub.channels.tf.vertexApiVersionHint',
        options: [
          { value: 'v1', label: 'v1' },
          { value: 'v1beta1', label: 'v1beta1' }
        ]
      },
      {
        key: 'vertexProjectId',
        target: 'settings',
        settingKey: 'vertex_project_id',
        widget: 'input',
        labelKey: 'nasub.channels.tf.vertexProjectId',
        placeholder: 'my-project-123',
        hintKey: 'nasub.channels.tf.vertexProjectIdHint',
        visibleWhen: { key: 'vertexKeyType', equals: 'api_key' }
      },
      {
        key: 'other',
        target: 'other',
        widget: 'input',
        labelKey: 'nasub.channels.tf.vertexRegion',
        placeholderKey: 'nasub.channels.tf.vertexRegionPh',
        hintKey: 'nasub.channels.tf.vertexRegionHint',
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
