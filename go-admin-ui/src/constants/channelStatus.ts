/**
 * 渠道行的状态映射（复合状态列与详情弹窗共用，后台/工作台同源）。
 * 主状态优先级：推送失败 > 推送中 > 自动禁用 > 已停用 > 已启用；
 * 平台管控与禁用失败是叠加的小标签（设计 portal-upload-and-my-channels §4.5）。
 * 文案键复用 nasub.channels.* 现有命名，新增的只补「停用中」。
 */
import type { ChannelItem, SupplyRow, SupplySyncError } from '@/api/nasub'

export interface StatusView {
  labelKey: string
  tag: 'success' | 'info' | 'warning' | 'danger'
}

/** 主状态视图。 */
export function channelStatusView(row: Pick<ChannelItem, 'push_state' | 'status' | 'status_pending'>): StatusView {
  if (row.push_state === 'failed') return { labelKey: 'nasub.channels.pushFailed', tag: 'danger' }
  if (row.push_state === 'partial') return { labelKey: 'nasub.channels.pushPartial', tag: 'warning' }
  if (row.push_state === 'pushing') return { labelKey: 'nasub.channels.pushPushing', tag: 'warning' }
  if (row.push_state === 'pending') return { labelKey: 'nasub.channels.pushPending', tag: 'warning' }
  if (row.status === 3) return { labelKey: 'nasub.channels.autoDisabled', tag: 'danger' }
  if (row.status === 2) {
    return { labelKey: row.status_pending ? 'nasub.channels.disabling' : 'nasub.channels.disabled', tag: 'info' }
  }
  return { labelKey: 'nasub.channels.enabled', tag: 'success' }
}

/** 「!」警示的说明：远端回填的 status_reason 优先；空串 = 调用方回退通用文案。 */
export function statusReasonOf(row: { other_info?: string }): string {
  try {
    const reason = JSON.parse(row.other_info || '{}')?.status_reason
    if (typeof reason === 'string' && reason.trim()) return reason
  } catch { /* other_info 非法 JSON 时走通用文案 */ }
  return ''
}

// 上游全 key 禁用的占位话术——有更具体的按 key 报错时让位。
const upstreamAllKeysDisabled = 'All keys are disabled'

/** 多密钥渠道的按 key 禁用原因（channel_info.multi_key_disabled_reason，key
 *  索引 → 报错）：按 key 序拼成一句话；没有得空串。 */
export function multiKeyReasonOf(row: {
  channel_info?: { multi_key_disabled_reason?: Record<string, string> | null } | null
}): string {
  const reasons = row.channel_info?.multi_key_disabled_reason
  if (!reasons || typeof reasons !== 'object') return ''
  const parts = Object.keys(reasons)
    .sort((a, b) => Number(a) - Number(b))
    .map(k => {
      const reason = (reasons[k] || '').trim()
      return reason ? `#${Number(k) + 1} ${reason}` : ''
    })
    .filter(Boolean)
  return parts.join('；')
}

/** 自动禁用的悬浮原因链：status_reason → 多密钥按 key 报错 →（调用方兜底
 *  通用文案）。上游「All keys are disabled」是占位话术，让位给具体报错。 */
export function autoDisabledReasonOf(row: {
  other_info?: string
  channel_info?: { multi_key_disabled_reason?: Record<string, string> | null } | null
}): string {
  const sr = statusReasonOf(row)
  const mk = multiKeyReasonOf(row)
  if (mk) return sr && sr !== upstreamAllKeysDisabled ? `${sr}；${mk}` : mk
  return sr
}

/** 推送尚未落定的行（页面对这些行开轮询；全部落定即停）。 */
export function isPushing(row: Pick<ChannelItem, 'push_state'>): boolean {
  return row.push_state === 'pending' || row.push_state === 'pushing' || row.push_state === 'partial'
}

// ---- 远端上架状态（供应商版站点回填 other_info.supplier_publication）----
// 同步链路把远端整行 JSON（含 other_info）缓存进 placement 并随列表 API 透传，
// 这里只做解析与视图映射；state 语义来自远端 fork（config_invalid 等）。

/** 远端上架管线的回填结构（供应商版 new-api fork 私有格式）。 */
export interface SupplierPublication {
  state: string
  note_code?: string
  /** 远端已翻译的人类可读原因（如「HTTP 400：API Key 长度不能小于 20」）。 */
  customer_message?: string
  duplicate_of?: number
  customer_channels?: Array<unknown> | null
}

/** 上架状态小标签的视图。 */
export interface PublicationView {
  labelKey: string
  tag: StatusView['tag']
}

/** 解析渠道行的远端上架状态：缺字段/非法 JSON/空 state 得 null。 */
export function publicationOf(row: { other_info?: string }): SupplierPublication | null {
  try {
    const pub = JSON.parse(row.other_info || '{}')?.supplier_publication
    if (pub && typeof pub.state === 'string' && pub.state.trim()) return pub as SupplierPublication
  } catch { /* other_info 非法 JSON 时视为无上架状态 */ }
  return null
}

const publicationViews: Record<string, PublicationView> = {
  config_invalid: { labelKey: 'nasub.channels.publicationInvalid', tag: 'warning' },
  publication_failed: { labelKey: 'nasub.channels.publicationFailed', tag: 'danger' },
  publication_duplicate: { labelKey: 'nasub.channels.publicationDuplicate', tag: 'danger' },
  publication_processing: { labelKey: 'nasub.channels.publicationProcessing', tag: 'info' }
}

/** state → 标签视图：published = 上架成功不打扰；未知 state 走兜底（防远端新增状态静默丢失）。 */
export function publicationView(pub: SupplierPublication): PublicationView | null {
  if (pub.state === 'published') return null
  return publicationViews[pub.state] ?? { labelKey: 'nasub.channels.publicationFallback', tag: 'warning' }
}

/** 翻译函数形（发布文案/兜底文案都按它注入；台账等模块复用）。 */
export type Translate = (key: string, params?: Record<string, unknown>) => string

const publicationNoteKeys: Record<string, string> = {
  multi_key_publication_unsupported: 'nasub.channels.publicationNoteMultiKey',
  duplicate_channel: 'nasub.channels.publicationNoteDuplicate',
  no_compatible_models: 'nasub.channels.publicationNoteNoModels'
}

/** 悬浮说明：远端已翻译的 customer_message 优先，其次已知 note_code 文案，兜底拼原始 state/note。 */
export function publicationHint(pub: SupplierPublication, t: Translate): string {
  if (pub.customer_message && pub.customer_message.trim()) return pub.customer_message
  const noteKey = pub.note_code ? publicationNoteKeys[pub.note_code] : undefined
  // duplicate 文案带 #{id} 占位，缺 duplicate_of 时退回兜底，避免出现空洞
  if (noteKey && !(pub.note_code === 'duplicate_channel' && !pub.duplicate_of)) {
    return pub.note_code === 'duplicate_channel' ? t(noteKey, { id: pub.duplicate_of }) : t(noteKey)
  }
  return t('nasub.channels.publicationHintFallback', { state: pub.state, note: pub.note_code ?? '' })
}

// ---- 主表「同步错误」列（SuppliesPanel，批次行的子渠道同步问题汇总）----
// 后端 supplySyncErrors 按 SupplyRow.sync_errors 下发（每渠道一条，封顶 20），
// 这里只做文案拼装与标签配色；推送态/上架/自动禁用的文案键全部复用渠道
// 状态列（channelStatusView / publicationView / publicationHint）的那一套；
// 处置提示按后端下发的名字翻译，旧钥（换钥未送达）单列一行并标红。

// ---- 处置提示（后端按名字下发，页面按名字翻译；没有名字的旧后端退回原文）----
const hintKeys: Record<string, string> = {
  resubmit_key: 'nasub.channels.hintResubmitKey',
  stale_key: 'nasub.channels.staleKeyHint'
}

/** 处置提示的文案：已知名字走语言包，否则原样透传后端文本。 */
export function syncHintText(code: string | undefined, hint: string | undefined, t: Translate): string {
  const key = code ? hintKeys[code] : undefined
  return key ? t(key) : (hint ?? '')
}

/** 已持续多久：不满一分钟「刚刚」，之后按分钟/小时/天取整（只报最大的一档）。 */
export function elapsedText(seconds: number, t: Translate): string {
  if (seconds < 60) return t('nasub.channels.elapsedNow')
  if (seconds < 3600) return t('nasub.channels.elapsedMinutes', { n: Math.floor(seconds / 60) })
  if (seconds < 86400) return t('nasub.channels.elapsedHours', { n: Math.floor(seconds / 3600) })
  return t('nasub.channels.elapsedDays', { n: Math.floor(seconds / 86400) })
}

/** 旧钥那一行：还在跑上一把密钥的站点数 + 已持续多久（since 缺省只报站点数）。
 *  stopped>0 时带上「其中 N 个站点已停投」后缀（方案决策点 D3C）：站点恢复
 *  后恢复轮把旧钥投放停了，重新提交密钥才恢复。 */
export function staleKeyLine(count: number, since: number | undefined, t: Translate, now = Date.now(), stopped = 0): string {
  const sites = t('nasub.channels.staleKeySites', { count })
  const base = since
    ? t('nasub.channels.staleKeyLine', { sites, elapsed: elapsedText(Math.max(0, Math.floor(now / 1000 - since)), t) })
    : t('nasub.channels.staleKeyLineNoSince', { sites })
  return stopped > 0 ? `${base} · ${t('nasub.channels.staleKeyStoppedLine', { count: stopped })}` : base
}

/** 修改渠道的应答里没收到新密钥的站点数（没带密钥或全部收到得 0）。 */
export function keyMissedCount(data: { pending_pools?: number[]; key_pending_pools?: number[] } | null | undefined): number {
  return data?.key_pending_pools?.length ?? 0
}

const syncPushStateKeys: Record<string, string> = {
  failed: 'nasub.channels.pushFailed',
  partial: 'nasub.channels.pushPartial',
  pushing: 'nasub.channels.pushPushing',
  pending: 'nasub.channels.pushPending'
}

/** 问题渠道总数：未封顶计数优先，缺省回退列表长度（旧后端无计数字段）。 */
export function supplySyncIssueCount(row: Pick<SupplyRow, 'sync_errors' | 'sync_error_count'>): number {
  return row.sync_error_count ?? row.sync_errors?.length ?? 0
}

/** 一条问题的行内文案：推送态（+处置提示/站点报错原文）、上架状态说明、自动禁用
 *  （+远端原因）、仍在跑旧钥的站点。 */
export function supplySyncIssueText(e: SupplySyncError, t: Translate, now = Date.now()): string {
  const parts: string[] = []
  if (e.push_state) {
    parts.push(t(syncPushStateKeys[e.push_state] ?? 'nasub.channels.pushState'))
    // hint 是系统自己的处置提示（按名字翻译：创建失败须重新提交密钥），供应商
    // 也看得到；error 是站点报错原话（仅管理员），两者可同时在场。旧钥的提示
    // 归下面那一行说（带站点数与时长），这里不重复。
    if (e.hint_code !== 'stale_key') {
      const hint = syncHintText(e.hint_code, e.hint, t)
      if (hint) parts.push(hint)
    }
    if (e.error) parts.push(e.error)
  }
  if (e.publication) {
    const view = publicationView(e.publication)
    const hint = publicationHint(e.publication, t)
    // 上架标签 + 具体原因拼一句（如「上架配置不完整：远端站点不支持多密钥渠道上架」）
    parts.push(view ? `${t(view.labelKey)}：${hint}` : hint)
  }
  if (e.auto_disabled) {
    parts.push(e.reason ? `${t('nasub.channels.autoDisabledBrief')}：${e.reason}` : t('nasub.channels.autoDisabled'))
  }
  if (e.stale_keys && e.stale_keys > 0) {
    parts.push(staleKeyLine(e.stale_keys, e.stale_keys_since, t, now, e.stale_stopped ?? 0))
  } else if (e.hint_code === 'stale_key') {
    // 站点数没跟下来（旧后端的形状）：退回提示原文，不让这一条静默消失
    const hint = syncHintText(e.hint_code, e.hint, t)
    if (hint) parts.push(hint)
  }
  return parts.join('；')
}

/** 悬浮逐行文案：渠道名：问题。 */
export function supplySyncIssueLines(row: Pick<SupplyRow, 'sync_errors'>, t: Translate): string[] {
  return (row.sync_errors ?? []).map(e => `${e.name || `#${e.channel_id}`}：${supplySyncIssueText(e, t)}`)
}

/** 标签配色：有处置提示 / 站点报错原文 / 自动禁用 / 换钥未送达 / 上架失败·重复
 *  → danger（红），其余 warning。 */
export function supplySyncIssueDanger(row: Pick<SupplyRow, 'sync_errors'>): boolean {
  return (row.sync_errors ?? []).some(
    e =>
      !!e.hint ||
      !!e.stale_keys ||
      !!e.error ||
      !!e.auto_disabled ||
      e.publication?.state === 'publication_failed' ||
      e.publication?.state === 'publication_duplicate'
  )
}
