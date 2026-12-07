/**
 * 添加供货页的密钥纯逻辑（页面与单测共用）：行扫描 / 去重计数、按粘贴
 * 内容自动识别添加模式、Vertex JSON 凭据的逐段校验、提交体组装。
 * 口径与后端 create.go 对齐：CleanKey 逐行 trim 丢空行、dedupKeys 本批
 * 去重保序、mode 三态、multi_key_mode 仅多密钥聚合携带。
 */

export type UploadMode = 'single' | 'batch' | 'multi_to_single'

export interface KeyScan {
  /** 去重后的密钥（保序） */
  keys: string[]
  /** 非空行数 */
  count: number
  /** 本批重复行数 */
  deduped: number
}

/** 按行扫描密钥：trim、丢空行、去重保序（首个出现者胜）。 */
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

/** Vertex JSON 凭据（非 api_key 模式）：每段密钥须是合法 JSON；返回第一段
 *  非法文本的序号（1 起），全部合法返回 0。 */
export function vertexJsonBadAt(raw: string): number {
  let i = 0
  for (const line of (raw ?? '').split(/\r?\n/)) {
    const s = line.trim()
    if (!s) continue
    i++
    try {
      JSON.parse(s)
    } catch {
      return i
    }
  }
  return 0
}

/** Azure 三段式密钥（资源段|密钥|API版本）逐行校验统计（与后端 parseAzureKey
 *  同口径：每行恰好三段且段段非空；聚合多行的资源段/版本一致性交给后端，
 *  这里只管「形状像不像」）。total 数非空行，ok 数可上传行，firstBad 是第一
 *  处不合规格的行号（1 起，全合法为 0）。 */
export interface AzureKeyStats {
  ok: number
  bad: number
  total: number
  firstBad: number
  /** 首个坏行的原因（awsClaudeProxy 区分「缺 BaseURL」与「不在白名单」） */
  firstBadKind?: 'shape' | 'whitelist'
}

export function azureKeyStats(raw: string): AzureKeyStats {
  const st: AzureKeyStats = { ok: 0, bad: 0, total: 0, firstBad: 0 }
  let i = 0
  for (const line of (raw ?? '').split(/\r?\n/)) {
    const s = line.trim()
    if (!s) continue
    i++
    st.total++
    const parts = s.split('|')
    if (parts.length === 3 && parts.every(p => p.trim())) {
      st.ok++
    } else {
      st.bad++
      if (st.firstBad === 0) st.firstBad = i
    }
  }
  return st
}

/** OpenAI 密钥（sk-...）只数行不限格式：任意非空行都计「可上传」（对齐
 *  tokenrio——sk 前缀的深浅校验交给上游探测，客户端不拦）。同一统计形状，
 *  bad 恒 0。 */
export function openaiKeyStats(raw: string): AzureKeyStats {
  const st: AzureKeyStats = { ok: 0, bad: 0, total: 0, firstBad: 0 }
  for (const line of (raw ?? '').split(/\r?\n/)) {
    if (!line.trim()) continue
    st.total++
    st.ok++
  }
  return st
}

/** AWS Claude 代理形态（每行 密钥,BaseURL）逐行校验：逗号或空格分隔恰好
 *  两段；BaseURL 须落在 AWS 官方地址白名单（bedrock-mantle/{region}.api.aws、
 *  bedrock-runtime/{region}.amazonaws.com、aws-external-anthropic/{region}.api.aws，
 *  region 非空、scheme 可省）——口径与后端 parseAwsClaudeProxyKey 一致
 *  （聚合多行的 Base URL 一致性由后端把关）。 */
export function awsClaudeProxyStats(raw: string): AzureKeyStats {
  const st: AzureKeyStats = { ok: 0, bad: 0, total: 0, firstBad: 0 }
  let i = 0
  for (const line of (raw ?? '').split(/\r?\n/)) {
    const s = line.trim()
    if (!s) continue
    i++
    st.total++
    const parts = s.split(/[,\s]+/).filter(Boolean)
    const baseOk = parts.length === 2 && parts.every(p => p.trim()) && awsClaudeProxyBaseOk(parts[1]!)
    if (baseOk) {
      st.ok++
    } else {
      st.bad++
      if (st.firstBad === 0) {
        st.firstBad = i
        st.firstBadKind = parts.length === 2 ? 'whitelist' : 'shape'
      }
    }
  }
  return st
}

function awsClaudeProxyBaseOk(base: string): boolean {
  const u = base.replace(/\/+$/, '').replace(/^https?:\/\//i, '').toLowerCase()
  return /^(bedrock-mantle\.[a-z0-9-]+\.api\.aws|bedrock-runtime\.[a-z0-9-]+\.amazonaws\.com|aws-external-anthropic\.[a-z0-9-]+\.api\.aws)$/.test(u)
}

/** 自动识别添加模式：单行 = 单个、多行 = 批量；singleOnly（Vertex API 密钥
 *  模式）恒为单个；Vertex JSON 模式按完整 JSON 对象计数（手动粘贴半截
 *  对象不计，落定后自然归单个）。 */
export function autoMode(raw: string, opts: { singleOnly?: boolean; vertexJson?: boolean } = {}): UploadMode {
  if (opts.singleOnly) return 'single'
  if (opts.vertexJson) {
    let objects = 0
    for (const line of (raw ?? '').split(/\r?\n/)) {
      const s = line.trim()
      if (!s) continue
      try {
        JSON.parse(s)
        objects++
      } catch { /* 半截输入不计 */ }
    }
    return objects > 1 ? 'batch' : 'single'
  }
  return scanKeys(raw).count > 1 ? 'batch' : 'single'
}

export interface UploadPayloadInput {
  templateId: number
  label: string
  key: string
  mode: UploadMode
  /** 多密钥聚合策略：random | polling（仅该模式携带） */
  multiKeyMode?: string
  /** 模板模型的子集；空 = 全量（不送，后端取模板全量） */
  models?: string
  /** 出口代理（多行：1 行=全批共用；多行=与密钥逐行对应），socks5/http(s) */
  proxy?: string
  /** RPM 上限（0 = 关闭保护；>0 时后端组合进渠道 setting） */
  rpm_limit?: number
  /** RPM 爬坡分钟（0–60；仅在 rpm_limit>0 时随提交） */
  rpm_ramp_minutes?: number
  extra?: Record<string, unknown>
}

/** 组装上号提交体：字段与后端 CreateRequest 一一对应。 */
export function buildUploadPayload(input: UploadPayloadInput): Record<string, unknown> {
  const payload: Record<string, unknown> = {
    template_id: input.templateId,
    label: input.label.trim(),
    key: input.key,
    mode: input.mode
  }
  if (input.mode === 'multi_to_single' && input.multiKeyMode) {
    payload.multi_key_mode = input.multiKeyMode
  }
  if (input.proxy && input.proxy.trim()) {
    payload.proxy = input.proxy.trim()
  }
  if (input.rpm_limit && input.rpm_limit > 0) {
    payload.rpm_limit = input.rpm_limit
  }
  if (input.rpm_ramp_minutes && input.rpm_ramp_minutes > 0) {
    payload.rpm_ramp_minutes = input.rpm_ramp_minutes
  }
  if (input.models && input.models.trim()) {
    payload.models = input.models.trim()
  }
  if (input.extra && Object.keys(input.extra).length > 0) {
    payload.extra = input.extra
  }
  return payload
}

/** 渠道分组选项（上传页「分类→分组→模型」级联的第二级）：所选分类下启用
 *  模板按 group_id 去重——后端 Types() 每个启用模板一行，分组字段随行下发
 *  （group_id/group_name/group_enabled）。停用分组不作为方案出现：目录行
 *  照发（查看弹窗解析分组名等显示侧要用），级联按 group_enabled 过滤——
 *  上号页不可见亦不可选，与后端 createMatched 的 enabled 校验同口径。只有
 *  **启用模板带可选模型**的分组才可选：模板 models 为空的组匹配不出任何
 *  渠道（后端按模型无交集跳过），不该作为方案出现——出现就是一个「点进
 *  去模型列表为空」的死胡同。 */
export interface GroupOption {
  id: number
  name: string
}

export interface ChannelTypeRowLike {
  type: number
  group_id?: number
  group_name?: string
  /** 分组启停（nasub_channel_group.enabled）：false = 停用组，不进级联。 */
  group_enabled?: boolean
  models?: string
}

export function groupOptions(typeRows: ChannelTypeRowLike[], type: number): GroupOption[] {
  const names = new Map<number, string>()
  const withModels = new Set<number>()
  for (const r of typeRows) {
    if (r.type !== type || !r.group_id) continue
    // 停用分组：不可见亦不可选
    if (r.group_enabled === false) continue
    if (!names.has(r.group_id)) {
      names.set(r.group_id, r.group_name || `#${r.group_id}`)
    }
    if ((r.models || '').split(',').some(s => s.trim())) {
      withModels.add(r.group_id)
    }
  }
  const out: GroupOption[] = []
  for (const [id, name] of names) {
    if (withModels.has(id)) {
      out.push({ id, name })
    }
  }
  return out
}

/** 所选分组的模型候选：该分组行 models 的并集（去重保序）——后端目录侧行
 *  级已按「类型级停用名单 + 分组范围」摘除（matchClaims 同口径），前端只管
 *  聚合，所见即所选；匹配定型侧同口径兜底。 */
export function modelsOfGroup(typeRows: ChannelTypeRowLike[], type: number, groupId: number): string[] {
  const out: string[] = []
  for (const r of typeRows) {
    if (r.type !== type || r.group_id !== groupId) continue
    for (const m of (r.models || '').split(',').map(s => s.trim()).filter(Boolean)) {
      if (!out.includes(m)) out.push(m)
    }
  }
  return out
}

export interface MatchPayloadInput {
  /** 渠道分类（new-api 渠道类型号）；匹配在所选分组的启用模板里按模型交集进行 */
  type: number
  /** 渠道分组（nasub_channel_group）：必选，匹配只在该分组的启用模板里进行 */
  groupId: number
  /** 标识：留空后端自动生成 auto- 批次标识 */
  label: string
  key: string
  /** 匹配路径只允许 single / multi_to_single（后端 checkMatchMode） */
  mode: UploadMode
  /** 多密钥聚合策略：random | polling（仅该模式携带） */
  multiKeyMode?: string
  /** 勾选的模型清单：后端与所选分组的启用模板求交集，交集非空即命中 */
  models: string[]
  /** 出口代理：匹配口径只有共用一行（命中数由系统算出，无行序可对应） */
  proxy?: string
  /** AWS 的密钥形态（bedrock / claude_proxy）：随提交下发，后端按形态
   *  解析密钥（claude_proxy = 每行 密钥,BaseURL）；空 = 类型默认形态 */
  key_mode?: string
  rpm_limit?: number
  rpm_ramp_minutes?: number
  extra?: Record<string, unknown>
}

/** 组装匹配上号提交体（template_id=0 的匹配路径）：分类 + 分组 + 模型是
 *  主键，模板由后端在该分组的启用模板里按模型交集挑选——每命中一个模板
 *  落一条渠道，配置存主表。 */
export function buildMatchPayload(input: MatchPayloadInput): Record<string, unknown> {
  const payload: Record<string, unknown> = {
    type: input.type,
    group_id: input.groupId,
    template_id: 0,
    label: input.label.trim(),
    key: input.key,
    mode: input.mode,
    models: input.models.join(',')
  }
  if (input.mode === 'multi_to_single' && input.multiKeyMode) {
    payload.multi_key_mode = input.multiKeyMode
  }
  if (input.key_mode) {
    payload.key_mode = input.key_mode
  }
  if (input.proxy && input.proxy.trim()) {
    payload.proxy = input.proxy.trim()
  }
  if (input.rpm_limit && input.rpm_limit > 0) {
    payload.rpm_limit = input.rpm_limit
  }
  if (input.rpm_ramp_minutes && input.rpm_ramp_minutes > 0) {
    payload.rpm_ramp_minutes = input.rpm_ramp_minutes
  }
  if (input.extra && Object.keys(input.extra).length > 0) {
    payload.extra = input.extra
  }
  return payload
}
