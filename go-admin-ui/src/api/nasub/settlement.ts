/**
 * 结账 / 结算流水 endpoints —— 从 api/nasub/index.ts 按域拆出（barrel 保持原导入路径）。
 */
import request from '@/utils/request'
import type { ApiResponse, PageResult } from '@/types/api'

// ---- 结账 / 结算流水 ----

/** 登记一笔结账：billIds 是本次结清的批次账单——服务端置为已结算并指向本笔
 *  流水，全有或全无（混进别家的、已结算的或不存在的账单整笔拒绝）。本笔
 *  的消耗与面额由服务端从账单冻结值算出，前端不传；paidAt 可补记期间；
 *  exchangeRate 冻结本笔换算口径（支付金额 = 面额 ÷ 汇率，两位小数）。 */
export function recordSettlement(id: number, data: {
  amountUsd: number; note: string; paidAt?: number; reversesId?: number; billIds?: number[]
  exchangeRate?: number
}) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/users/${id}/settlements`, method: 'post', data
  })
}

/** 结账流水的一行明细。kind 标明口径：supply = 批次账单（上传批次 × 账单日，
 *  当前口径）；channel = 批次口径之前的渠道账单（只读历史）；item = 更早的
 *  冻结明细（渠道 × 结算窗口）。 */
export interface SettlementItemRow {
  kind: 'supply' | 'channel' | 'item'
  /** 账单 id（账单口径的明细才有）。 */
  billId?: number
  /** 账单日期（UTC 的 2006-01-02；账单口径的明细才有）。 */
  billDate?: string
  /** 批次（渠道主表行）id——批次账单才有。 */
  supplyId?: number
  /** 批次标识 / 渠道名（冻结）。 */
  name: string
  /** 渠道分类号（new-api 渠道号）与渠道分组名——批次账单才有。 */
  type?: number
  group?: string
  /** 出账时批次在册的渠道数——批次账单才有。 */
  channelCount?: number
  /** 渠道 id——存量渠道账单与冻结明细才有（软删后仍可回溯）。 */
  channelId?: number
  template: string
  pool: string
  faceUsd: number
  rate: number
  payableUsd: number
  /** 出账窗口（上一条账单的期末到这一条的期末）或结算窗口，Unix 秒。 */
  windowStart: number
  windowEnd: number
}

/** 登记结账弹窗的一行：一条未结算的批次账单——某个上传批次在某个账单日
 *  的增量，面额与生效折扣在记账时点冻结。billId 是结算勾选的键。 */
export interface SettleBillRow {
  billId: number
  /** UTC 日期（2006-01-02）。 */
  billDate: string
  /** 批次（渠道主表行）。 */
  supplyId: number
  /** 批次标识（冻结）。 */
  label: string
  /** 渠道分类号（new-api 渠道号）。 */
  type: number
  groupId: number
  group: string
  faceUsd: number
  rate: number
  payableUsd: number
  /** 冻结时点该分组有待审批的折扣申请——本张按现价冻结，审批通过后自下一张账起才变。 */
  ratePending?: boolean
}

/** 一张账单的逐渠道消耗明细（出账时点冻结的面额）：一张账单的明细面额之
 *  和等于账单面额；折扣随账单冻结，结算金额 = 面额 × 折扣。 */
export interface SettleBillChannelRow {
  channelId: number
  /** 冻结的推送名。 */
  channelName: string
  /** 冻结的批次标识。 */
  label: string
  faceUsd: number
  rate: number
  payableUsd: number
}

/** 登记结账弹窗的账单列表：合计覆盖全部筛选行（非仅本页）。 */
export interface SettleBillsResp {
  count: number
  pageIndex: number
  pageSize: number
  faceTotal: number
  payableTotal: number
  bills: SettleBillRow[]
}

export interface SettlementRow {
  id: number
  /** 支付金额（面额 ÷ 汇率，两位小数）。 */
  amountUsd: number
  /** 消耗：原始面额之和（美元；冻结，旧数据/冲销行为 0）。 */
  usedUsd: number
  /** 面额：面额×折扣 之和（结算金额合计；冻结）。 */
  settleUsd: number
  /** 登记时采用的美元兑人民币汇率（冻结；0 = 旧数据未记）。 */
  exchangeRate: number
  note: string
  /** 期间时间（Unix 秒；补记时与录入时间不同）。 */
  paidAt?: number
  /** >0：本行冲销那一行（金额为负）。 */
  reversesId: number
  /** 本行已被冲销的合计（净额 = amountUsd − reversed）。 */
  reversed: number
  /** 录入时间（Unix 秒）。 */
  createdAt: number
  /** 结账明细（冻结，可回溯）：结清的批次账单 / 存量渠道账单 / 旧冻结明细。 */
  items: SettlementItemRow[]
}

/** 结账明细弹窗读的流水字段：SettlementRow（供应商的流水行，时间用
 *  paidAt/createdAt）与 SettlementLogRow（日志行，madeAt 是期间口径）的公共
 *  部分，两种行都能直接交给 SettlementDetailDialog。 */
export interface SettlementDetailLike {
  amountUsd: number
  usedUsd: number
  settleUsd: number
  exchangeRate: number
  note: string
  paidAt?: number
  createdAt: number
  madeAt?: number
  reversed: number
  items?: SettlementItemRow[]
}

/** A supplier's payments, newest first; start/end are Unix seconds and the
 *  answer is one page ({ list, count }) with the window's net total (sumUsd,
 *  all filtered rows, reversals deducted). */
export function listSettlements(id: number, params?: Record<string, unknown>) {
  return request<ApiResponse<PageResult<SettlementRow> & { sumUsd?: number }>>(
    { url: `/api/v1/nasub/users/${id}/settlements`, method: 'get', params }
  )
}

/** 未结算的批次账单列表（登记结账弹窗勾选）：按批次标识模糊 / 渠道分类 /
 *  渠道分组过滤 + 分页，合计覆盖全部筛选行（非仅本页）。label/type/group_id
 *  与后端 form 标签同名（camelCase 会静默不生效）。 */
export function listSettleItems(id: number, params?: {
  label?: string; type?: number; group_id?: number; pageIndex?: number; pageSize?: number
}) {
  return request<ApiResponse<SettleBillsResp>>({ url: `/api/v1/nasub/users/${id}/settle-items`, method: 'get', params })
}

/** 一张账单的渠道消耗明细（登记结账弹窗点账单日展开；已结算账单同样可查）。 */
export function listSettleBillChannels(id: number, billId: number) {
  return request<ApiResponse<SettleBillChannelRow[]>>(
    { url: `/api/v1/nasub/users/${id}/settle-items/${billId}/channels`, method: 'get' }
  )
}

/** One settlement in the cross-supplier log (backend SettlementAllRow). */
export interface SettlementLogRow {
  id: number
  userId: number
  username: string
  nickName: string
  /** 支付金额（面额 ÷ 汇率，两位小数）。 */
  amountUsd: number
  /** 消耗：原始面额之和（美元；冻结，旧数据/冲销行为 0）。 */
  usedUsd: number
  /** 面额：面额×折扣 之和（结算金额合计；冻结）。 */
  settleUsd: number
  /** 登记时采用的美元兑人民币汇率（冻结；0 = 旧数据未记）。 */
  exchangeRate: number
  note: string
  /** >0：本行冲销那一行（金额为负）。 */
  reversesId: number
  /** 本行已被冲销的合计（净额 = amountUsd − reversed）。 */
  reversed: number
  /** 录入时间（Unix 秒；补记时与期间不同）。 */
  createdAt: number
  by: string
  /** 期间时间（COALESCE(paid_at, created_at)）。 */
  madeAt: number
  /** 结账明细（冻结，可回溯）：结清的批次账单 / 存量渠道账单 / 旧冻结明细。 */
  items: SettlementItemRow[]
}

/** 结账日志: everyone's settlements, server-paged, fuzzy supplier filters. */
export function listAllSettlements(params: Record<string, unknown>) {
  return request<ApiResponse<PageResult<SettlementLogRow> & { sumUsd?: number }>>(
    { url: '/api/v1/nasub/settlements/all', method: 'get', params }
  )
}
