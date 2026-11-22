import axios from 'axios'

import request from '@/utils/request'
import { useUserStore } from '@/stores/user'
import { getToken } from '@/utils/auth'
import type { ApiResponse, Id, PageResult } from '@/types/api'

/** nasub（供应商上号）endpoints。信封之外没有第二种响应形态。 */

// ---- 号池 ----

export interface PoolDialect {
  id: string
  label: string
  note: string
}

export interface PoolView {
  id: number
  name: string
  base_url: string
  dialect: string
  accept_new: boolean
  quota_per_unit: number
  version: number
  pat_set: boolean
  reason?: string
}

export interface PoolControl {
  name: string
  accept_new?: boolean
  base_url: string
  pat: string
  dialect?: string
  confirm_address_change?: boolean
}

export interface PoolTestStep {
  name: string
  ok: boolean
  message?: string
}

export function listPoolDialects() {
  return request<ApiResponse<PoolDialect[]>>({ url: '/api/v1/nasub/pool-dialects', method: 'get' })
}

export function listPools(params?: { name?: string; all?: string; pageIndex?: number; pageSize?: number }) {
  return request<ApiResponse<{ list: PoolView[]; count: number }>>({ url: '/api/v1/nasub/pools', method: 'get', params })
}

export function getPool(id: number) {
  return request<ApiResponse<PoolView>>({ url: '/api/v1/nasub/pools/' + id, method: 'get' })
}

export function addPool(data: PoolControl, proof: string) {
  return request<ApiResponse<{ id: number }>>({
    url: '/api/v1/nasub/pools', method: 'post', data,
    headers: { 'X-NaSub-Proof': proof }
  })
}

export function updatePool(id: number, data: PoolControl, proof: string) {
  return request<ApiResponse<unknown>>({
    url: '/api/v1/nasub/pools/' + id, method: 'put', data,
    headers: { 'X-NaSub-Proof': proof }
  })
}

export function delPool(id: number, proof: string) {
  return request<ApiResponse<unknown>>({
    url: '/api/v1/nasub/pools/' + id, method: 'delete',
    headers: { 'X-NaSub-Proof': proof }
  })
}

export function testPool(data: PoolControl & { id: number }) {
  return request<ApiResponse<{ ok: boolean; steps: PoolTestStep[] }>>({
    url: '/api/v1/nasub/pools/test', method: 'post', data
  })
}

export interface PoolSyncView {
  poolId: number
  enabled: boolean
  intervalS: number
  windowS: number
  maxWindows: number
  cursor: number
  paused: string
  failures: number
  lastError: string
  rowsTotal: number
  openConflicts: number
}

export function getPoolSync(id: number) {
  return request<ApiResponse<PoolSyncView>>({ url: `/api/v1/nasub/pools/${id}/sync`, method: 'get' })
}

export function setPoolSync(id: number, data: { enabled: boolean; interval_s: number; window_s: number; max_windows: number }) {
  return request<ApiResponse<unknown>>({ url: `/api/v1/nasub/pools/${id}/sync`, method: 'put', data })
}

export function resetPoolSync(id: number, backfill_days: number) {
  return request<ApiResponse<unknown>>({ url: `/api/v1/nasub/pools/${id}/sync/reset`, method: 'post', data: { backfill_days }})
}

export interface SyncConflict {
  ID: number
  PoolId: number
  Kind: string
  LogId: number
  Count: number
  FirstSeen: number
  LastSeen: number
}

export function listPoolConflicts(id: number) {
  return request<ApiResponse<SyncConflict[]>>({ url: `/api/v1/nasub/pools/${id}/conflicts`, method: 'get' })
}

export function resolvePoolConflict(poolId: number, id: number) {
  return request<ApiResponse<{ resumed: boolean }>>({
    url: `/api/v1/nasub/pools/${poolId}/conflicts/resolve`, method: 'post', data: { id }
  })
}

// ---- 供应商 ----

export interface SupplierView {
  userId: number
  username: string
  nickName: string
  status: string
  createBy: number
  madeAt: number
  channels: number
  /** 已结合计（增量口径：全部流水金额之和）。 */
  settlement: number
  /** 已用（美元，对账口径，含软删渠道）。 */
  used: number
  /** 待结 = 已用 − 已结；负数为预付结余。 */
  pending: number
}

/** Supplier list, server-paged; username and nickname match fuzzily. */
export function listSuppliers(params?: Record<string, unknown>) {
  return request<ApiResponse<PageResult<SupplierView>>>({ url: '/api/v1/nasub/users', method: 'get', params })
}

/** Creates the account and marks it a supplier in one step (workspace role). */
export function createSupplier(data: { username: string; password: string; nickName: string }) {
  return request<ApiResponse<{ id: number }>>({ url: '/api/v1/nasub/users', method: 'post', data })
}

/** 登记一笔结账（金额为本次结算金额；channelIds 为本次结清的渠道——服务端
 *  按各自水位冻结明细；paidAt 可补记期间；reversesId>0 为冲销）；需 proof。 */
export function recordSettlement(id: number, data: {
  amountUsd: number; note: string; paidAt?: number; reversesId?: number; channelIds?: number[]
}, proof: string) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/users/${id}/settlements`, method: 'post', data,
    headers: { 'X-NaSub-Proof': proof }
  })
}

/** 对账摘要（登记结账弹窗的数据源）：与工作台同源同口径。 */
export function getReconciliation(id: number) {
  return request<ApiResponse<OwnSettlements>>({ url: `/api/v1/nasub/users/${id}/reconciliation`, method: 'get' })
}

/** 一条结账覆盖的一个渠道的冻结明细。 */
export interface SettlementItemRow {
  channelId: number
  name: string
  template: string
  pool: string
  faceUsd: number
  rate: number
  payableUsd: number
  windowStart: number
  windowEnd: number
  /** 该渠道结算前的水位（上次结款时间）。 */
  watermark?: number
}

/** 登记结账弹窗的按渠道可选行：过滤 + 分页；窗口 = 渠道自己的水位（剩余结款）。 */
export interface SettleItemsResp {
  start: number
  end: number
  count: number
  pageIndex: number
  pageSize: number
  faceTotal: number
  payableTotal: number
  degraded?: string[]
  channels: SettlementItemRow[]
}

/** 按渠道结算行：勾选哪些渠道结哪些，应付合计随勾选联动（跨页保留）。 */
export function listSettleItems(id: number, params?: {
  name?: string; poolId?: number; templateId?: number; pageIndex?: number; pageSize?: number
}) {
  return request<ApiResponse<SettleItemsResp>>({ url: `/api/v1/nasub/users/${id}/settle-items`, method: 'get', params })
}

/** One recorded payment of one supplier (dto.SettlementRow). */
export interface SettlementRow {
  id: number
  amountUsd: number
  note: string
  /** 期间时间（Unix 秒；补记时与录入时间不同）。 */
  paidAt?: number
  /** >0：本行冲销那一行（金额为负）。 */
  reversesId: number
  /** 本行已被冲销的合计（净额 = amountUsd − reversed）。 */
  reversed: number
  /** 录入时间（Unix 秒）。 */
  createdAt: number
  /** 结账渠道明细（冻结，可回溯）。 */
  items: SettlementItemRow[]
}

/** A supplier's payments, newest first; start/end are Unix seconds and the
 *  answer is one page ({ list, count }) with the window's net total (sumUsd,
 *  all filtered rows, reversals deducted). */
export function listSettlements(id: number, params?: Record<string, unknown>) {
  return request<ApiResponse<PageResult<SettlementRow> & { sumUsd?: number }>>(
    { url: `/api/v1/nasub/users/${id}/settlements`, method: 'get', params }
  )
}

// ---- 渠道 ----

export interface ChannelPlacementView {
  state: string
  pool_id?: number
  pool_name?: string
  error?: string
  newapi_channel_id?: number
  state_at?: number
  stale?: boolean
}

export interface ChannelItem {
  id: number
  label: string
  newapi_channel_id: number
  pool_id: number
  pool_name: string
  template_id?: number
  template_name: string
  /** 本渠道结算折扣覆盖；缺省 = 随模板。 */
  settle_rate?: number
  /** 模板折扣（继承的基准价）。 */
  template_rate: number
  name: string
  type: number
  status: number
  models: string
  test_model?: string
  group: string
  used_quota: number
  response_time: number
  created_time: number
  exists: boolean
  deleted_at?: number
  owner?: { user_id: number; username: string; admin_id: number; admin_username: string }
  push_state: string
  placements: ChannelPlacementView[]
  status_pending?: boolean
  channel_info?: { multi_key_size?: number }
}

export interface ChannelTypeView {
  type: number
  template_id: number
  template_name: string
  /** Admin side only: the template's upstream address never reaches suppliers. */
  base_url?: string
  models: string
  pool_id: number
  group: string
}

/** 消耗汇总：当前过滤集（全部页，非仅本页）的消耗合计，结算口径。
 *  live=false 时是快照兜底（日志聚合暂不可读）。 */
export interface ChannelsUsageSummary {
  count: number
  used_dollar: number
  /** 所属号池为登录凭据接入（用户名:密码）——禁用/删除由远端平台管控。 */
  platform_managed?: boolean
  live: boolean
}

/** 渠道列表页：useTable 只读 list/count，面板另读 usage（消耗汇总）。 */
export interface ChannelsPage {
  list: ChannelItem[]
  count: number
  pageIndex?: number
  pageSize?: number
  usage?: ChannelsUsageSummary
}

/** 渠道列表（服务端分页，活动渠道一页）。 */
export function listChannels(params?: Record<string, unknown>) {
  return request<ApiResponse<ChannelsPage>>({ url: '/api/v1/nasub/channels', method: 'get', params })
}

export function getChannel(id: number) {
  return request<ApiResponse<ChannelItem>>({ url: '/api/v1/nasub/channels/' + id, method: 'get' })
}

/** 上号：校验后落库进推送队列，返回本地 id；worker 异步推送并回填远程 id。 */
export function addChannel(data: Record<string, unknown>, proof: string) {
  return request<ApiResponse<{ ids: number[] }>>({
    url: '/api/v1/nasub/channels', method: 'post', data,
    headers: { 'X-NaSub-Proof': proof }
  })
}

/** Test options as new-api's channel test takes them; all optional. */
export interface ChannelTestOptions {
  model?: string
  endpoint_type?: string
  stream?: boolean
}

export function testChannel(id: number, poolId?: number, data?: ChannelTestOptions) {
  return request<ApiResponse<{ success: boolean; message: string; time: number }>>({
    url: `/api/v1/nasub/channels/${id}/test`, method: 'post', params: poolId ? { pool_id: poolId } : undefined, data,
    // a live upstream test runs to 90s server-side; the global 10s would cut it off
    timeout: 100000
  })
}

export function setChannelStatus(id: number, status: number, proof: string) {
  return request<ApiResponse<{ pending_pools?: number[] }>>({
    url: '/api/v1/nasub/channels/' + id + '/status', method: 'post', data: { status },
    headers: { 'X-NaSub-Proof': proof }
  })
}

/** 修改渠道密钥：远端全部投放同步替换 + 本地密封更新；需 proof。 */
export function setChannelKey(id: number, key: string, proof: string) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/channels/${id}/key`, method: 'put', data: { key },
    headers: { 'X-NaSub-Proof': proof }
  })
}

/** 渠道结算折扣（每人每渠道各自定价）：rate=null 清除回随模板；需 proof。 */
export function setChannelRate(id: number, rate: number | null, proof: string) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/channels/${id}/settle-rate`, method: 'put', data: { rate },
    headers: { 'X-NaSub-Proof': proof }
  })
}

export function delChannel(id: number) {
  return request<ApiResponse<{ pending_pools?: number[] }>>({ url: '/api/v1/nasub/channels/' + id, method: 'delete' })
}

export function restoreChannel(id: number) {
  return request<ApiResponse<unknown>>({ url: `/api/v1/nasub/channels/${id}/restore`, method: 'post' })
}

export function retryPlacement(id: number, poolId: number) {
  return request<ApiResponse<unknown>>({ url: `/api/v1/nasub/channels/${id}/placements/${poolId}/retry`, method: 'post' })
}

export function cancelPlacement(id: number, poolId: number) {
  return request<ApiResponse<unknown>>({ url: `/api/v1/nasub/channels/${id}/placements/${poolId}`, method: 'delete' })
}

export function listChannelTypes() {
  return request<ApiResponse<ChannelTypeView[]>>({ url: '/api/v1/nasub/channel-types', method: 'get' })
}

export function listPoolNames() {
  return request<ApiResponse<{ id: number; name: string; accept_new: boolean; enabled?: boolean }[]>>(
    { url: '/api/v1/nasub/pool-names', method: 'get' }
  )
}

// ---- 日志与看板 ----

export interface LogRow {
  pool_id: number
  pool_name: string
  id: number
  created_at: number
  type: number
  channel_id: number
  channel_name: string
  model_name: string
  quota: number
  /** quota in dollars, divided by the backend at the home pool's unit. */
  quota_usd: number
  prompt_tokens: number
  completion_tokens: number
  use_time: number
  is_stream: boolean
  content: string
  user_id: number
  username: string
  token_id: number
  token_name: string
  ip: string
  group: string
  request_id: string
  upstream_request_id: string
  /** new-api's log.other JSON -- the backend masks it for non-supers. */
  other: string
}

export interface LogsPage {
  logs: LogRow[]
  total: number
  stat: { quota: number; quota_usd: number; rpm: number; tpm: number; concurrency: number }
  notices?: { degraded?: { pool_id: number; name?: string; reason: string }[] }
  channel_names?: Record<string, string>
  /** local channel id -> owner name; admins only. */
  owners?: Record<string, string>
}

export function listLogs(params: Record<string, unknown>) {
  return request<ApiResponse<LogsPage>>({ url: '/api/v1/nasub/logs', method: 'get', params })
}

export function listLogGroups() {
  return request<ApiResponse<string[]>>({ url: '/api/v1/nasub/logs/groups', method: 'get' })
}

/**
 * Download the usage-log CSV. The route sits behind the JWT middleware, and
 * window.open cannot carry the Authorization header -- the export button used
 * to open a 401 envelope in a tab. So this fetches with the same header the
 * shared client sends and hands back the blob for the caller to save.
 *
 * A raw axios call rather than request(): its response interceptor destructures
 * {code, msg} off every body, which turns a Blob into a code-less rejection.
 * An error that arrives as a JSON envelope is unwrapped here so the caller can
 * show its message.
 */
export async function downloadLogs(params: Record<string, unknown>): Promise<Blob> {
  const headers: Record<string, string> = {}
  if (useUserStore().token) {
    headers.Authorization = 'Bearer ' + getToken()
  }
  const res = await axios.get(process.env.VUE_APP_BASE_API + '/api/v1/nasub/logs/export', {
    params, responseType: 'blob', headers
  })
  const blob = res.data as Blob
  if (blob.type && !blob.type.includes('csv')) {
    const text = await blob.text()
    let msg = text
    try {
      msg = (JSON.parse(text) as { msg?: string }).msg || text
    } catch {
      // not a JSON envelope; the raw text is the message
    }
    throw new Error(msg)
  }
  return blob
}

// ---- 结账 / 审计 ----

/**
 * Download one supplier's period statement as CSV — same fetch-with-header
 * dance as downloadLogs (window.open cannot carry the Authorization header).
 */
export async function downloadStatement(id: number, params: { start: number; end: number }): Promise<Blob> {
  const headers: Record<string, string> = {}
  if (useUserStore().token) {
    headers.Authorization = 'Bearer ' + getToken()
  }
  const res = await axios.get(process.env.VUE_APP_BASE_API + `/api/v1/nasub/users/${id}/statement`, {
    params, responseType: 'blob', headers
  })
  const blob = res.data as Blob
  if (blob.type && !blob.type.includes('csv')) {
    const text = await blob.text()
    let msg = text
    try {
      msg = (JSON.parse(text) as { msg?: string }).msg || text
    } catch {
      // not a JSON envelope; the raw text is the message
    }
    throw new Error(msg)
  }
  return blob
}

/** One settlement in the cross-supplier log (backend SettlementAllRow). */
export interface SettlementLogRow {
  id: number
  userId: number
  username: string
  nickName: string
  amountUsd: number
  note: string
  /** >0：本行冲销那一行（金额为负）。 */
  reversesId: number
  /** 本行已被冲销的合计（净额 = amountUsd − reversed）。 */
  reversed: number
  /** 期间时间（Unix 秒；补记的款带 paidAt）。 */
  paidAt?: number
  /** 录入时间（Unix 秒；补记时与期间不同）。 */
  createdAt: number
  by: string
  /** 期间时间（COALESCE(paid_at, created_at)）。 */
  madeAt: number
  /** 结账渠道明细（冻结，可回溯）。 */
  items: SettlementItemRow[]
}

/** 结账日志: everyone's settlements, server-paged, fuzzy supplier filters. */
export function listAllSettlements(params: Record<string, unknown>) {
  return request<ApiResponse<PageResult<SettlementLogRow> & { sumUsd?: number }>>(
    { url: '/api/v1/nasub/settlements/all', method: 'get', params }
  )
}

// ---- 数据看板 ----

export interface OwnSettlements {
  usedUsd: number
  settledUsd: number
  pendingUsd: number
  /** 最近一笔结账时间（Unix 秒）；未结过账则无。 */
  lastSettledAt?: number
  asOf?: number
  /** 自上次结账以来的增量（有上次结账才有）：面额与按折扣加权的应付。 */
  sinceLastFaceUsd?: number
  sinceLastPayableUsd?: number
  payments: { id: number; amountUsd: number; note: string; paidAt?: number; createdAt: number }[]
}

export function getOwnSettlements() {
  return request<ApiResponse<OwnSettlements>>({ url: '/api/v1/nasub/settlements', method: 'get' })
}

// ---- proof 与品牌 ----

export function issueProof(data: { purpose: string; password: string }) {
  return request<ApiResponse<{ proof: string; expires_in: number }>>({
    url: '/api/v1/nasub/security/proof', method: 'post', data
  })
}

export type NaSubId = Id

// ---- 模板 ----

export interface TemplateItem {
  id: number
  name: string
  channelType: number
  baseUrl: string
  models: string
  groupName: string
  poolId: number
  poolName: string
  priority: number
  weight: number
  /** 结算折扣：应付 = 面额消耗 × 折扣（1 = 按面额）。 */
  settleRate: number
  enabled: boolean
}

export interface TemplateControl {
  name: string
  channelType: number
  baseUrl: string
  models: string
  groupName: string
  poolId: number
  priority: number
  weight: number
  settleRate?: number
}

export interface TemplateQuery {
  name?: string
  poolId?: number
  channelType?: number
  all?: string
  pageIndex?: number
  pageSize?: number
}

export function listTemplates(params?: TemplateQuery) {
  return request<ApiResponse<{ list: TemplateItem[]; count: number }>>({
    url: '/api/v1/nasub/templates', method: 'get', params
  })
}

export function addTemplate(data: TemplateControl, proof: string) {
  return request<ApiResponse<{ id: number }>>({
    url: '/api/v1/nasub/templates', method: 'post', data,
    headers: { 'X-NaSub-Proof': proof }
  })
}

export function updateTemplate(id: number, data: TemplateControl, proof: string) {
  return request<ApiResponse<unknown>>({
    url: '/api/v1/nasub/templates/' + id, method: 'put', data,
    headers: { 'X-NaSub-Proof': proof }
  })
}

export function setTemplateStatus(id: number, enabled: boolean, proof: string) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/templates/${id}/status`, method: 'put', data: { enabled },
    headers: { 'X-NaSub-Proof': proof }
  })
}

export function delTemplate(id: number) {
  return request<ApiResponse<unknown>>({ url: '/api/v1/nasub/templates/' + id, method: 'delete' })
}

/** 号池远端 new-api 的分组列表（模板表单的分组下拉数据源）。 */
export function listPoolGroups(poolId: number) {
  return request<ApiResponse<string[]>>({ url: `/api/v1/nasub/pools/${poolId}/groups`, method: 'get' })
}

