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
