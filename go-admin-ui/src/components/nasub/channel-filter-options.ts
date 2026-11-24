import type { ChannelTypeView } from '@/api/nasub'

/**
 * 站点与模板筛选联动（ChannelsPanel）。模板只属于一个站点：选了站点，
 * 模板选项收窄到该站点的模板（与上号表单"先选站点再选模板"同一步调）；
 * 选了模板，站点选项收窄到它所在的站点。纯函数，规则全在单测里钉死。
 */

export interface FilterOption {
  id: number
  name: string
}

/** 模板下拉选项：启用模板按 template_id 去重（types 每渠道类型一条，
 *  同模板多类型会重复）；选了站点只留该站点的模板。 */
export function templateOptionsOf(types: ChannelTypeView[], poolId?: number): FilterOption[] {
  const seen = new Map<number, string>()
  for (const tp of types) {
    if (poolId && tp.pool_id !== poolId) continue
    if (!seen.has(tp.template_id)) seen.set(tp.template_id, tp.template_name)
  }
  return [...seen.entries()].map(([id, name]) => ({ id, name }))
}

/** 站点下拉选项：全部站点；选了模板则只剩该模板所在的站点。 */
export function poolOptionsOf(pools: FilterOption[], types: ChannelTypeView[], templateId?: number): FilterOption[] {
  const tp = templateId ? types.find(t => t.template_id === templateId) : undefined
  return tp ? pools.filter(p => p.id === tp.pool_id) : pools
}

/** 站点切换后已选模板是否保留：模板属于新站点才保留。清空站点（poolId
 *  为空）也保留——模板单独筛选仍有效，站点本就随它隐含；模板不在 types
 *  （已停用）不保留，让搜索别带着一个查不出结果的选择。 */
export function templateKeptAfterPoolChange(
  types: ChannelTypeView[],
  templateId: number | undefined,
  poolId: number | undefined
): boolean {
  if (!templateId || !poolId) return true
  return types.some(tp => tp.template_id === templateId && tp.pool_id === poolId)
}
