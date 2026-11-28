/**
 * 渠道行的状态映射（复合状态列与详情弹窗共用，后台/工作台同源）。
 * 主状态优先级：推送失败 > 推送中 > 自动禁用 > 已停用 > 已启用；
 * 平台管控与禁用失败是叠加的小标签（设计 portal-upload-and-my-channels §4.5）。
 * 文案键复用 nasub.channels.* 现有命名，新增的只补「停用中」。
 */
import type { ChannelItem } from '@/api/nasub'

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

/** 推送尚未落定的行（页面对这些行开轮询；全部落定即停）。 */
export function isPushing(row: Pick<ChannelItem, 'push_state'>): boolean {
  return row.push_state === 'pending' || row.push_state === 'pushing' || row.push_state === 'partial'
}
