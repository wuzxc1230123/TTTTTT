/**
 * nasub 结算域 endpoints ——「配置与运维 · 结算记录」页（全库账单）、供应
 * 商管理页行上的「结算」弹窗（单供应商账单）与工作台「结算记录」页（调用
 * 者自己的账单：供应商与子代理同一入口，各自一本账）。账单由后端 worker
 * 每天按天按模型从请求日志自动出账（折扣取站点推送规则），前端只读。
 */
import request from '@/utils/request'
import type { ApiResponse } from '@/types/api'

/** 一行账单：供应商 × 自然日。单供应商清单里 username/nickName 为空。 */
export interface SettlementRow {
  id: number
  supplierUserId: number
  username: string
  nickName: string
  /** 账单日（2006-01-02） */
  billDate: string
  /** 消耗合计（美元，未乘折扣） */
  usageUsd: number
  /** 结算金额合计（美元，用量 × 折扣） */
  amountUsd: number
  /** 聚合覆盖的日志行数快照 */
  logRows: number
  /** 生成来源（定时 / 手动重算的经手人） */
  generatedName: string
  /** 最近一次实际写账时间（unix 秒；值不变不写，时间不抖） */
  updatedAt: number
  /** 该供应商当前的结算锚点（结算到哪天，含；空 = 从未结算过） */
  settledThrough: string
  /** 距上次结算的未结用量（美元；无锚点时 = 累计） */
  sinceSettleUsage: number
  /** 距上次结算的未结金额（美元） */
  sinceSettleAmount: number
  /** 累计总用量（美元，到本行账单日为止） */
  cumulativeUsage: number
  /** 累计总金额（美元） */
  cumulativeAmount: number
  /** 该日的对账读数（跨站点取最差）：ok / diff / error / deferred；空 = 未核对 */
  reconcileState: string
}

/** 结算锚点（「上次结算」）：区间合计是落锚那刻的快照，不随重算追改。 */
export interface SettlementMarkView {
  settledThrough: string
  settledUsage: number
  settledAmount: number
  markedAt: number
  markedByName: string
}

/** 账单清单一页：合计覆盖全部筛选行（非仅本页）；mark 是结算锚点（单供应商与工作台面有值）。 */
export interface SettlementPage {
  list: SettlementRow[]
  count: number
  usageTotal: number
  amountTotal: number
  mark: SettlementMarkView | null
}

/** 账单明细里的一条模型行：rate 是加权有效折扣（amount/usage）。 */
export interface SettlementItem {
  modelName: string
  usageUsd: number
  rate: number
  amountUsd: number
}

/** 全库账单清单（服务端分页）；keyword 对供应商用户名/昵称模糊匹配，start/end 收窄账单日（含端点，两端须同空或同填）。 */
export function listSettlements(params?: {
  keyword?: string
  start?: string
  end?: string
  pageIndex?: number
  pageSize?: number
}) {
  return request<ApiResponse<SettlementPage>>({
    url: '/api/v1/nasub/settlements', method: 'get', params
  })
}

/** 一个供应商的账单清单（行上「结算」弹窗）：同一套日期过滤与合计，供应商固定。 */
export function listSupplierSettlements(id: number, params?: {
  start?: string
  end?: string
  pageIndex?: number
  pageSize?: number
}) {
  return request<ApiResponse<SettlementPage>>({
    url: `/api/v1/nasub/suppliers/${id}/settlements`, method: 'get', params
  })
}

/** 一张账单的逐模型明细（金额降序）：模型 / 用量 / 加权有效折扣 / 结算金额。 */
export function listSettlementItems(billId: number) {
  return request<ApiResponse<SettlementItem[]>>({
    url: `/api/v1/nasub/settlements/${billId}/items`, method: 'get'
  })
}

// ---- 工作台（供应商与子代理各自一本账）----

/**
 * 我的结算账单（工作台「结算记录」页）：可见面由服务端写死为调用者——
 * 供应商与子代理同一入口，各自只看自己的；同后台清单的日期过滤与合计。
 */
export function listPortalSettlements(params?: {
  start?: string
  end?: string
  pageIndex?: number
  pageSize?: number
}) {
  return request<ApiResponse<SettlementPage>>({
    url: '/api/v1/nasub/portal/settlements', method: 'get', params
  })
}

/**
 * 我的账单逐模型明细（工作台）：只能看自己的账单——别人的一律按不存在回。
 */
export function listPortalSettlementItems(billId: number) {
  return request<ApiResponse<SettlementItem[]>>({
    url: `/api/v1/nasub/portal/settlements/${billId}/items`, method: 'get'
  })
}

/**
 * 标记结算（管理端）：把供应商的账结算到 settledThrough（含）——此后
 * 「距上次结算」从这天之后起算；锚点只能前进、只能标到已出账的日子。
 */
export function markSettled(supplierUserId: number, settledThrough: string) {
  return request<ApiResponse<SettlementMarkView>>({
    url: '/api/v1/nasub/settlements/mark', method: 'post',
    data: { supplierUserId, settledThrough }
  })
}

/** 重算回执：实际写账张数（值不变不写，幂等）。 */
export interface SettlementRecomputeView {
  written: number
}

/**
 * 重算这一天（管理端，幂等全量）：默认沿用出账时的折扣快照（数据修复
 * 口径）；reprice = true 按当前规则重算单价。只能重算已出账的日子。
 */
export function recomputeSettlements(billDate: string, reprice = false) {
  return request<ApiResponse<SettlementRecomputeView>>({
    url: '/api/v1/nasub/settlements/recompute', method: 'post',
    data: { billDate, reprice }
  })
}
