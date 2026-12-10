/**
 * nasub 结算域 endpoints——「配置与运维 · 结算记录」页（全库账单）、供应
 * 商管理页行上的「结算」弹窗（单供应商账单 + 结算流程）与工作台「结算记
 * 录」页（调用者自己的账单）。账单由后端 worker 每天按天按模型从请求日
 * 志自动出账（折扣当场取站点推送规则），只承载消耗（用量 + 逐模型折扣）；
 * 「结算」是管理端动作：勾选未结账单、按汇率落一张结算单（母表 + 逐模型
 * 子表），汇率/结算金额/备注只存在结算单上。
 */
import request from '@/utils/request'
import type { ApiResponse } from '@/types/api'

/** 一行账单：供应商 × 自然日。家族口径清单（后台结算面）行上带归属。 */
export interface SettlementRow {
  id: number
  supplierUserId: number
  username: string
  nickName: string
  /** 账单日（2006-01-02） */
  billDate: string
  /** 消耗合计（美元，未乘折扣） */
  usageUsd: number
  /** 折后金额（美元，Σ 用量 × 折扣——结算金额 = 汇率 × 它） */
  amountUsd: number
  /** 最近一次实际写账时间（unix 秒；值不变不写，时间不抖） */
  updatedAt: number
  /** 是否已结算（挂进某张结算单） */
  settled: boolean
  /** 覆盖本账单的结算单 id（0 = 未结算） */
  settlementId: number
  /** 下面四个字段仅已结行有值（该次结算的母表口径） */
  settlementAmount: number
  exchangeRate: number
  remark: string
  /** 结算时间（unix 秒） */
  settledAt: number
}

/** 结算单关联的一条账单：哪一天的账、消耗多少。 */
export interface SettlementOrderBill {
  id: number
  billDate: string
  usageUsd: number
}

/** 结算单子表的一条模型明细：金额 = 汇率 × 用量 × 折扣。 */
export interface SettlementOrderItem {
  modelName: string
  usageUsd: number
  rate: number
  amount: number
}

/** 账单用量下钻的一条：某账单日里某站点某渠道在某模型上的消耗
 * （渠道名是站点侧推送名；日志保留 30 天，更早的账单下钻不出明细）。 */
export interface SettlementBillUsage {
  siteName: string
  channelName: string
  modelName: string
  requests: number
  usageUsd: number
}

/**
 * 结算单视图（母表 + 关联 + 子表）：Settle/Update 的回承与单查全量
 * （bills/items 齐填）；清单行与页级 lastOrder 只填母表字段（bills/items
 * 为 null——明细走单查）。
 */
export interface SettlementOrderView {
  id: number
  supplierUserId: number
  username: string
  nickName: string
  /** 结算到哪天（覆盖账单的最大账单日，含） */
  settledThrough: string
  billCount: number
  /** 结算用量快照（美元，Σ 覆盖账单用量） */
  settledUsage: number
  exchangeRate: number
  amount: number
  remark: string
  /** 结算时间（unix 秒） */
  createdAt: number
  createdByName: string
  bills?: SettlementOrderBill[] | null
  items?: SettlementOrderItem[] | null
}

/** 结算单清单一页（只显示已结算的数据）：合计覆盖全部筛选行（非仅本页）。 */
export interface SettlementOrderPage {
  list: SettlementOrderView[]
  count: number
  usageTotal: number
  amountTotal: number
}

/** 账单清单一页：合计覆盖全部筛选行（非仅本页）；lastOrder 是最近一张结算单的摘要（单供应商与工作台面有值）。 */
export interface SettlementPage {
  list: SettlementRow[]
  count: number
  usageTotal: number
  amountTotal: number
  lastOrder: SettlementOrderView | null
}

/**
 * 账单明细里的一条模型行：rate 是加权有效折扣（amount/usage）。账单只承
 * 载消耗——折后的钱（结算金额）要等结算时输入汇率才出现，只存结算单上。
 */
export interface SettlementItem {
  modelName: string
  usageUsd: number
  rate: number
  /** 消耗发生者（工作台分组口径）：子供应商的消耗已并入供应商账单，明细
      按此署名拆回各自账号；后台面留空 = 单一归属平铺 */
  ownerUserId?: number
  ownerName?: string
}

/** 全库账单清单（服务端分页）；keyword 对供应商用户名/昵称模糊匹配，start/end 收窄账单日（含端点，两端须同空或同填），settled 收窄结算状态（缺省 = 不限）。 */
export function listSettlements(params?: {
  keyword?: string
  start?: string
  end?: string
  settled?: boolean
  pageIndex?: number
  pageSize?: number
}) {
  return request<ApiResponse<SettlementPage>>({
    url: '/api/v1/nasub/settlements', method: 'get', params
  })
}

/** 一个供应商的账单清单（供应商管理页行上「结算」/「结算记录」弹窗，家族
 * 口径=该供应商 + 名下子供应商一起出，行上带归属）：同一套日期过滤与合计，
 * 供应商固定；settled 收窄结算状态——「结算」弹窗传 false 只办未结，
 * 「结算记录」弹窗按状态筛（缺省 = 不限）。 */
export function listSupplierSettlements(id: number, params?: {
  start?: string
  end?: string
  settled?: boolean
  pageIndex?: number
  pageSize?: number
}) {
  return request<ApiResponse<SettlementPage>>({
    url: `/api/v1/nasub/suppliers/${id}/settlements`, method: 'get', params
  })
}

/** 一张账单的逐模型明细（按折后基数降序）：模型 / 用量 / 加权有效折扣。 */
export function listSettlementItems(billId: number) {
  return request<ApiResponse<SettlementItem[]>>({
    url: `/api/v1/nasub/settlements/${billId}/items`, method: 'get'
  })
}

/**
 * 结算（管理端）：把 supplier 名下勾选的未结账单落成一张结算单（母表 +
 * 逐模型子表）。结算金额 = 汇率 × 用量 × 折扣（逐模型计算再求和），amount
 * 收最终值（前端预填计算合计、可手改）；所选账单须全部属于该供应商且未
 * 结算。
 */
export function createSettlement(supplierUserId: number, data: {
  billIds: number[]
  exchangeRate: number
  amount: number
  remark?: string
}) {
  return request<ApiResponse<SettlementOrderView>>({
    url: '/api/v1/nasub/settlements/settle', method: 'post',
    data: { supplierUserId, ...data }
  })
}

/** 一张账单的用量下钻（后台/工作台按 portal 区分端点）：站点 × 渠道 ×
 * 模型的消耗明细（哪个渠道的哪个模型刷了多少用量）。 */
export function listBillUsages(billId: number, portal = false) {
  return request<ApiResponse<SettlementBillUsage[]>>({
    url: portal
      ? `/api/v1/nasub/portal/settlements/${billId}/usages`
      : `/api/v1/nasub/settlements/${billId}/usages`,
    method: 'get'
  })
}

/**
 * 结算单清单（管理端，只显示已结算的数据——每行一次「结算」动作）：
 * keyword 对供应商用户名/昵称模糊匹配，start/end 收窄「结算到哪天」
 * （含端点，两端须同空或同填）；supplierUserId 收窄到该供应商，includeSubs
 * 与它同用=家族口径（该供应商 + 名下子供应商的单一起列，行上带归属）。
 * 行是母表口径，明细走单查。
 */
export function listSettlementOrders(params?: {
  keyword?: string
  start?: string
  end?: string
  supplierUserId?: number
  includeSubs?: boolean
  pageIndex?: number
  pageSize?: number
}) {
  return request<ApiResponse<SettlementOrderPage>>({
    url: '/api/v1/nasub/settlements/orders', method: 'get', params
  })
}

/** 一张结算单的完整视图：母表 + 关联账单清单 + 逐模型子表。 */
export function getSettlementOrder(id: number) {
  return request<ApiResponse<SettlementOrderView>>({
    url: `/api/v1/nasub/settlements/orders/${id}`, method: 'get'
  })
}

/**
 * 修改结算单（管理端）：只改母表的汇率/结算金额/备注——汇率变更时子表
 * 金额按新汇率重算；覆盖的账单与用量快照不动。
 */
export function updateSettlementOrder(id: number, data: {
  exchangeRate: number
  amount: number
  remark?: string
}) {
  return request<ApiResponse<SettlementOrderView>>({
    url: `/api/v1/nasub/settlements/orders/${id}`, method: 'put', data
  })
}

// ---- 工作台（供应商与子代理各自一本账）----

/**
 * 我的结算账单（工作台「结算记录」页）：可见面由服务端写死为调用者——
 * 供应商与子代理同一入口，各自只看自己的；行上带各自的结算字段，页头带
 * 最近一张结算单摘要。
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
