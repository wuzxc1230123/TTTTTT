/**
 * 渠道预警台账的类型与类别视图（页面的列与筛选共用；后端同源映射见
 * models.KeyAnomalyKindCategory——类别由 kind 派生随行下发，这里只做文案
 * 与配色映射，未知档位/类别走兜底，防后端新增档位时前端静默丢标签）。
 */

/** 台账类别（后端常量的镜像）：生命周期 = 渠道在站点上的存在性出了问题；
 *  推送 = 我方意图没有走完送达的路；站点 = 整站回读层面的异常。 */
export type AnomalyCategory = 'lifecycle' | 'push' | 'site'

export interface AnomalyTagView {
  labelKey: string
  tag: 'danger' | 'warning' | 'info'
}

const categoryViews: Record<AnomalyCategory, AnomalyTagView> = {
  lifecycle: { labelKey: 'nasub.anomalies.catLifecycle', tag: 'danger' },
  push: { labelKey: 'nasub.anomalies.catPush', tag: 'warning' },
  site: { labelKey: 'nasub.anomalies.catSite', tag: 'warning' }
}

/** 类别 → 标签视图；未知/缺省得 null（页面显示 —）。 */
export function anomalyCategoryView(category?: string): AnomalyTagView | null {
  if (!category) return null
  return categoryViews[category as AnomalyCategory] ?? null
}

/** 类别下拉的固定顺序（生命周期 → 推送 → 站点）。 */
export const anomalyCategories: AnomalyCategory[] = ['lifecycle', 'push', 'site']

const kindViews: Record<string, AnomalyTagView & { category: AnomalyCategory }> = {
  remote_deleted: { labelKey: 'nasub.anomalies.kindDeleted', tag: 'danger', category: 'lifecycle' },
  auto_disabled: { labelKey: 'nasub.anomalies.kindAuto', tag: 'danger', category: 'lifecycle' },
  still_enabled: { labelKey: 'nasub.anomalies.kindStill', tag: 'danger', category: 'lifecycle' },
  push_stuck: { labelKey: 'nasub.anomalies.kindPushStuck', tag: 'warning', category: 'push' },
  delivery_stuck: { labelKey: 'nasub.anomalies.kindDelivery', tag: 'warning', category: 'push' },
  site_read_error: { labelKey: 'nasub.anomalies.kindReadError', tag: 'warning', category: 'site' }
}

/** 类别下的类型清单（预警类型下拉按类别分组用）：与类型视图同源——新档位
 *  只在 kindViews 登记一次，下拉、列文案与配色就不会有谁漏掉。 */
export function anomalyKindsOf(category: AnomalyCategory): string[] {
  return Object.keys(kindViews).filter(kind => kindViews[kind].category === category)
}

/** 类型 → 标签视图（含所属类别）；未知 kind 走兜底。 */
export function anomalyKindView(kind: string): AnomalyTagView & { category: AnomalyCategory | null } {
  const view = kindViews[kind]
  if (view) return { ...view, category: view.category }
  return { labelKey: '', tag: 'info', category: null }
}

/** 类型的行内文案：已知 kind 走映射，未知原样显示（与后端新档位短暂错位时不空白）。 */
export function anomalyKindLabel(kind: string, t: (key: string) => string): string {
  const view = kindViews[kind]
  return view ? t(view.labelKey) : kind
}
