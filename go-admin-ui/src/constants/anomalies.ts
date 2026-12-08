/**
 * 同步异常台账的类型与类别视图（页面的列与筛选共用，后端同源映射见
 * channels.AnomalyCategoryOf）。类别是类型的粗分组，后端按 kind 派生随行
 * 下发；这里只做文案与配色映射，未知档位/类别走兜底——防后端新增档位时
 * 前端静默丢标签。
 */
import type { Translate } from '@/constants/channelStatus'

/** 台账类别（后端常量的镜像）：账务 = 消耗与出账口径对不上；配置 = 站点侧
 *  配置漂移；生命周期 = 渠道在站点上消失，或停在上一把密钥上。 */
export type AnomalyCategory = 'billing' | 'config' | 'lifecycle'

export interface AnomalyTagView {
  labelKey: string
  tag: 'danger' | 'warning' | 'info'
}

const categoryViews: Record<AnomalyCategory, AnomalyTagView> = {
  billing: { labelKey: 'nasub.anomalies.catBilling', tag: 'danger' },
  config: { labelKey: 'nasub.anomalies.catConfig', tag: 'warning' },
  lifecycle: { labelKey: 'nasub.anomalies.catLifecycle', tag: 'danger' }
}

/** 类别 → 标签视图；未知/缺省得 null（页面显示 —）。 */
export function anomalyCategoryView(category?: string): AnomalyTagView | null {
  if (!category) return null
  return categoryViews[category as AnomalyCategory] ?? null
}

/** 类别下拉的固定顺序（账务 → 配置 → 生命周期）。 */
export const anomalyCategories: AnomalyCategory[] = ['billing', 'config', 'lifecycle']

const kindViews: Record<string, AnomalyTagView & { category: AnomalyCategory }> = {
  quota_drop: { labelKey: 'nasub.anomalies.kindQuota', tag: 'danger', category: 'billing' },
  models_mismatch: { labelKey: 'nasub.anomalies.kindModels', tag: 'warning', category: 'config' },
  remote_deleted: { labelKey: 'nasub.anomalies.kindDeleted', tag: 'danger', category: 'lifecycle' },
  key_stale: { labelKey: 'nasub.anomalies.kindKeyStale', tag: 'danger', category: 'lifecycle' }
}

/** 类别下的类型清单（异常类型下拉按类别分组用）：与类型视图同源——新档位
 *  只在 kindViews 登记一次，下拉、列文案与配色就不会有谁漏掉。 */
export function anomalyKindsOf(category: AnomalyCategory): string[] {
  return Object.keys(kindViews).filter(kind => kindViews[kind].category === category)
}

/** 类型 → 标签视图（含所属类别，异常类型下拉按它分组）；未知 kind 走兜底。 */
export function anomalyKindView(kind: string): AnomalyTagView & { category: AnomalyCategory | null } {
  const view = kindViews[kind]
  if (view) return { ...view, category: view.category }
  return { labelKey: '', tag: 'info', category: null }
}

/** 类型的行内文案：已知 kind 走映射，未知原样显示（与后端新档位短暂错位时不空白）。 */
export function anomalyKindLabel(kind: string, t: Translate): string {
  const view = kindViews[kind]
  return view ? t(view.labelKey) : kind
}
