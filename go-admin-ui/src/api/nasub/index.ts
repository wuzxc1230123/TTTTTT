import axios from 'axios'

import request from '@/utils/request'
import { useUserStore } from '@/stores/user'
import { getToken } from '@/utils/auth'
import type { ApiResponse, PageResult } from '@/types/api'

/** nasub（供应商上号）endpoints。信封之外没有第二种响应形态。 */

// ---- 站点 ----

export interface PoolDialect {
  id: string
  label: string
  note: string
  /** 该类型站点的模板可选渠道类型（后端方言注册表下发，站点类型决定模板方式） */
  channel_types: number[]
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
  /** 凭据为 登录用户名:密码（渠道禁用/删除受远端平台管控）。 */
  login_mode?: boolean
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

export function testPool(data: PoolControl & { id: number }) {
  return request<ApiResponse<{ ok: boolean; steps: PoolTestStep[] }>>({
    url: '/api/v1/nasub/pools/test', method: 'post', data
  })
}

// ---- 供应商 ----

export interface SupplierView {
  userId: number
  username: string
  nickName: string
  status: string
  createBy: number
  /** 供应商类型：1 供应商 / 2 总代 / 3 子供应商（0/缺省按供应商读）。 */
  level: number
  madeAt: number
  /** 名下渠道数（含软删）；总代行 = 家族合计（自己+子供应商）。 */
  channels: number
  /** 已结合计（增量口径：全部流水金额之和）；总代行 = 家族合计。 */
  settlement: number
  /** 已用（美元，对账口径，含软删渠道）；总代行 = 家族合计。 */
  used: number
  /** 待结 = 已用 − 已结；负数为预付结余；子供应商行按其总代结账水位。 */
  pending: number
}

/** Supplier list, server-paged; username and nickname match fuzzily, level 1/2/3 filters the tier. */
export function listSuppliers(params?: Record<string, unknown>) {
  return request<ApiResponse<PageResult<SupplierView>>>({ url: '/api/v1/nasub/users', method: 'get', params })
}

/** Creates the account and marks it a supplier in one step (workspace role);
 *  level 1 供应商 / 2 总代，子供应商由总代在工作台创建。 */
export function createSupplier(data: { username: string; password: string; nickName: string; level?: number }) {
  return request<ApiResponse<{ id: number }>>({ url: '/api/v1/nasub/users', method: 'post', data })
}

/** 修改供应商账号：昵称必填；密码空 = 不改；level 0 = 不变、1↔2 可互转
 *  （联动工作台角色），3 子供应商的类型不可改。 */
export function updateSupplier(id: number, data: { nickName: string; password?: string; level?: number }) {
  return request<ApiResponse<unknown>>({ url: `/api/v1/nasub/users/${id}`, method: 'put', data })
}

/** 子供应商列表（总代工作台）：名下（create_by 链）level=3 的子供应商，
 *  渠道数/已用/已结/待结按总代的结账水位（与总代结算弹窗同口径）。 */
export function listSubSuppliers(params?: Record<string, unknown>) {
  return request<ApiResponse<PageResult<SupplierView>>>({ url: '/api/v1/nasub/portal/subs', method: 'get', params })
}

/** 总代创建子供应商：建号（工作台角色，归属本总代）+ level=3 档案，一步完成。 */
export function createSubSupplier(data: { username: string; password: string; nickName: string }) {
  return request<ApiResponse<{ id: number }>>({ url: '/api/v1/nasub/portal/subs', method: 'post', data })
}

/** 总代修改自己的子供应商：昵称必填，密码空 = 不改；类型不可改。 */
export function updateSubSupplier(id: number, data: { nickName: string; password?: string }) {
  return request<ApiResponse<unknown>>({ url: `/api/v1/nasub/portal/subs/${id}`, method: 'put', data })
}

/** 登记一笔结账（billIds 为本次结清的每日账单——服务端置为已结算并指向
 *  本笔流水；paidAt 可补记期间；usedUsd(消耗)/settleUsd(面额=面额×折扣之和)/
 *  exchangeRate 冻结本笔换算口径：支付金额 = 面额 ÷ 汇率，两位小数）；需 proof。 */
export function recordSettlement(id: number, data: {
  amountUsd: number; note: string; paidAt?: number; reversesId?: number; billIds?: number[]
  usedUsd?: number; settleUsd?: number; exchangeRate?: number
}, proof: string) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/users/${id}/settlements`, method: 'post', data,
    headers: { 'X-NaSub-Proof': proof }
  })
}

/** 一条结账覆盖的一个渠道的冻结明细（旧数据=冻结明细行，新数据=每日账单）。 */
export interface SettlementItemRow {
  channelId: number
  name: string
  template: string
  pool: string
  /** 弹窗过滤用：站点 id / 模板 id（冻结明细行为空）。 */
  poolId?: number
  templateId?: number
  /** 账单日期（2006-01-02；仅账单口径明细下发，旧冻结明细为空）。 */
  billDate?: string
  faceUsd: number
  /** 全周期当前消耗（快照计数器，仅弹窗预览）。 */
  faceAllUsd?: number
  rate: number
  payableUsd: number
  windowStart: number
  windowEnd: number
  /** 该渠道结算前的水位（上次结款时间）。 */
  watermark?: number
}

/** 登记结账弹窗的一行：一条未结算的每日账单（记账时点冻结的渠道增量
 *  与其生效折扣）。billId 是结算勾选的键。 */
export interface SettleBillRow {
  billId: number
  /** UTC 日期（2006-01-02）。 */
  billDate: string
  channelId: number
  name: string
  template: string
  pool: string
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

/** 折扣申请的一行（admin 全量列表与 portal「我的申请」共用）。 */
export interface RateApplyView {
  id: number
  /** 申请的渠道分组 id（折扣与「渠道分组」挂钩）。 */
  channelGroupId: number
  /** 分组名（分组已删时为空，展示兜底 #id）。 */
  groupName: string
  /** 分组的渠道类型（new-api 渠道号，展示标签用）。 */
  channelType: number
  ownerUserId: number
  username: string
  nickName: string
  /** 申请折扣。 */
  rate: number
  /** 该 (申请人, 分组) 当前的生效折扣（最新通过的申请 > 分组折扣 > 1）。 */
  effectiveRate: number
  /** 申请人名下模板绑定该分组的渠道数（含软删）。 */
  affectedChannels: number
  reason: string
  /** 1 待审批 / 2 已通过 / 3 已驳回 / 4 已作废。 */
  status: number
  reviewedByName: string
  createdAt: number
  reviewedAt?: number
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

/** 未结算的每日账单列表（登记结账弹窗勾选）：过滤 + 分页，合计随勾选联动。
 *  pool_id/template_id 与后端 form 标签同名（camelCase 会静默不生效）。 */
export function listSettleItems(id: number, params?: {
  name?: string; pool_id?: number; template_id?: number; pageIndex?: number; pageSize?: number
}) {
  return request<ApiResponse<SettleBillsResp>>({ url: `/api/v1/nasub/users/${id}/settle-items`, method: 'get', params })
}

// ---- 折扣申请（特殊折扣：按渠道分组申请，管理员审批） ----

/** 折扣申请列表（后台全量）：状态/分组/账号筛选。 */
export function listRateApplies(params?: {
  status?: number; username?: string; group_id?: number; pageIndex?: number; pageSize?: number
}) {
  return request<ApiResponse<PageResult<RateApplyView>>>({ url: '/api/v1/nasub/rate-applies', method: 'get', params })
}

/** 审批：action = approve | reject（需 proof，purpose rate.review）。 */
export function reviewRateApply(id: number, action: 'approve' | 'reject', proof: string) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/rate-applies/${id}/review`, method: 'post',
    data: { action }, headers: { 'X-NaSub-Proof': proof }
  })
}

/** 折扣信息的一行（工作台）：名下启用中渠道（经模板绑定）挂着的启用分组。
 *  rate 是当前实际计价的生效折扣（自己的最新通过申请 > 总代家族折扣 >
 *  分组折扣，与账单同规则）；无特殊折扣时 rate = refRate。pending：该分组
 *  还有待审批的申请——通过前账单仍按 rate 走。 */
export interface RateGroupRow {
  groupId: number
  groupName: string
  /** 分组的渠道类型（new-api 渠道号，展示标签用）。 */
  channelType: number
  /** 分组折扣（渠道分组页配置）。 */
  refRate: number
  /** 当前生效折扣。 */
  rate: number
  /** 启用中、模板绑定该分组的名下渠道数。 */
  channels: number
  pending: boolean
}

/** 启用分组的折扣信息（工作台）：名下渠道绑定的启用分组一行一条，全量返回。 */
export function listOwnRateGroups(params?: { pageIndex?: number; pageSize?: number }) {
  return request<ApiResponse<PageResult<RateGroupRow>>>({ url: '/api/v1/nasub/portal/rate-applies/groups', method: 'get', params })
}

/** 我的折扣申请（工作台）：每行带该分组当前的生效折扣；状态/分组筛选。 */
export function listOwnRateApplies(params?: { status?: number; group_id?: number; pageIndex?: number; pageSize?: number }) {
  return request<ApiResponse<PageResult<RateApplyView>>>({ url: '/api/v1/nasub/portal/rate-applies', method: 'get', params })
}

/** 发起折扣申请：分组须启用中且名下有渠道（经模板）绑定；同分组再次提交时自动作废旧的待审批申请。 */
export function createRateApply(data: { channelGroupId: number; rate: number; reason?: string }) {
  return request<ApiResponse<{ id: number; voided?: number }>>({ url: '/api/v1/nasub/portal/rate-applies', method: 'post', data })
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
  /** 生效折扣（通过的类型折扣申请 > 类型默认折扣 > 1，只读展示）。 */
  settle_rate: number
  /** 类型默认折扣（折扣模板页配置的兜底价）。 */
  type_rate: number
  name: string
  type: number
  status: number
  models: string
  group: string
  used_quota: number
  /** UsedQuota 换算的美元（÷主站点 quota_per_unit），列表接口下发。 */
  used_dollar?: number
  /** 远端行字段：调度与连通性（详情弹窗/状态列用）。 */
  priority?: number
  weight?: number
  test_time?: number
  /** 远端回填的杂项 JSON（status_reason 状态原因在其中）。 */
  other_info?: string
  response_time: number
  created_time: number
  exists: boolean
  deleted_at?: number
  owner?: { user_id: number; username: string; admin_id: number; admin_username: string }
  push_state: string
  placements: ChannelPlacementView[]
  status_pending?: boolean
  /** 所属站点为登录凭据接入：禁用/删除会被远端平台拒绝（动态下发）。 */
  platform_managed?: boolean
  /** spec 冻结的类型附加配置（修改弹窗回填用；供应商端不含 base_url 与
   *  模板基线字段——映射/覆盖/标签是管理员配置不回显）。编辑表单只消费
   *  other/settings/openai_organization/base_url 四个动态字段。 */
  edit_extra?: {
    other?: string
    settings?: string
    openai_organization?: string
    base_url?: string
    model_mapping?: string
    status_code_mapping?: string
    header_override?: string
    param_override?: string
    tag?: string
    /** 远端行口径 0/1；null = 未设置。管理员回填用。 */
    auto_ban?: number | null
  }
  /** spec 冻结的密钥模式与聚合策略（表格配置详情展示；非机密）。 */
  spec_mode?: string
  spec_multi_key_mode?: string
  /** spec 冻结的分组（表格配置详情展示）。 */
  spec_group?: string
  /** spec 冻结的出口代理与 RPM（修改弹窗回填；owner 可见可改）。 */
  edit_setting?: { proxy?: string; rpm_limit?: number; rpm_ramp_minutes?: number }
  other?: string
  settings?: string
  openai_organization?: string
  base_url?: string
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
  /** 模板冻结的调度参数（上号时随模板下发；方案芯片悬浮展示）。 */
  priority?: number
  weight?: number
  /** 模板已提供的区域/版本（extra.other，非机密）：供应商据此可免填
   *  Vertex 部署地区（自己填的值仍会覆盖模板），「填入默认值」按钮同源。 */
  other?: string
  /** 模板的模型映射基线（extra.model_mapping，非机密）：高级选项预填可编辑。 */
  model_mapping?: string
  /** 模板的出口代理（解密后下发）：仅管理员侧（代上号表单预填）；供应商端
   *  不回传——运营方基础设施不下发，供应商代理框从零填自己的中继。 */
  proxy?: string
}

/** 消耗汇总：当前过滤集（全部页，非仅本页）的消耗合计，结算口径。
 *  stale=true 时 SUM 失败——数字未知而非 0（显示「暂不可用」）。 */
export interface ChannelsUsageSummary {
  count: number
  used_dollar: number
  /** 汇总读失败：数字未知而非 0。 */
  stale?: boolean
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

/** 匹配上号的逐命中回执：每个「请求模型 ∩ 模板模型 ≠ ∅」的模板一条——
 *  命中即已同步推送落库（channel_id/newapi_channel_id），失败带原因
 *  （定型失败/站点不可用/推送失败），兄弟命中互不影响。 */
export interface ChannelMatchOutcome {
  template_id: number
  template_name: string
  pool_id: number
  /** 本次推送的模型 = 请求模型 ∩ 模板清单（模板顺序） */
  models: string
  ok: boolean
  channel_id?: number
  newapi_channel_id?: number
  msg?: string
}

/** 上号：校验后在请求内同步推送并落库，返回本地 id。
 *  标识留空时后端自动生成（label 回显），批量重复行去重（deduped）；
 *  匹配上号（template_id=0）另回 supply_id（主表行）与逐命中 matches。 */
export function addChannel(data: Record<string, unknown>, proof: string) {
  return request<ApiResponse<{ ids: number[]; label?: string; deduped?: number;
    supply_id?: number; matches?: ChannelMatchOutcome[] }>>({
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

/** 修改渠道：key 留空保持各站点现有密钥（系统不保存密钥，新密钥随保存
 *  推送到全部投放站点）；models 为可用模型范围补丁（缺省不动，
 *  送出即经服务端 pickModels 校验替换，随修改同步全部投放站点）；extra
 *  只带编辑表单管理的键（管理员带
 *  全量基线键：出现的替换/空串清空，缺的保留）。
 *  供应商的 extra 只含动态字段，基线由服务端强制保留。
 *  relay = 出口代理/RPM（服务端组合进渠道 setting；与 extra 同为 patch：
 *  字段出现才改，显式空清除——表单恒回填现值，保存即无副作用）。 */
export function setChannelKey(
  id: number,
  key: string,
  extra: Record<string, unknown> | undefined,
  proof: string,
  opts?: { models?: string; proxy?: string; rpm_limit?: number; rpm_ramp_minutes?: number }
) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/channels/${id}/key`, method: 'put',
    data: {
      key, extra,
      models: opts?.models,
      proxy: opts?.proxy,
      rpm_limit: opts?.rpm_limit,
      rpm_ramp_minutes: opts?.rpm_ramp_minutes
    },
    headers: { 'X-NaSub-Proof': proof }
  })
}

export function retryPlacement(id: number, poolId: number) {
  return request<ApiResponse<unknown>>({ url: `/api/v1/nasub/channels/${id}/placements/${poolId}/retry`, method: 'post' })
}

/** 直接测官方的逐密钥结果：多密钥（聚合）渠道一行一把，单个渠道一行。 */
export interface DirectKeyResult {
  key_index: number
  model: string
  ok: boolean
  secs: number
  msg?: string
}

/** 直接测官方（不经 New API）：本服务按渠道类型构造对官方的原始请求，
 *  经渠道出口代理、用站点上的原始密钥逐一验证。model 留空取清单第一个，
 *  content 留空随机友好语。没有可用代理时不发送（暂时无法检测）。 */
export function testChannelDirect(id: number, opts?: { model?: string; content?: string }) {
  return request<ApiResponse<{ results: DirectKeyResult[] }>>({
    url: `/api/v1/nasub/channels/${id}/test-direct`, method: 'post',
    data: { model: opts?.model ?? '', content: opts?.content ?? '' }
  })
}

export function listChannelTypes() {
  return request<ApiResponse<ChannelTypeView[]>>({ url: '/api/v1/nasub/channel-types', method: 'get' })
}

/** 站点下拉项（pool-names 接口）：id/name 即选择器所需，enabled 供提示。 */
export interface PoolName {
  id: number
  name: string
  accept_new: boolean
  enabled?: boolean
}

export function listPoolNames() {
  return request<ApiResponse<PoolName[]>>(
    { url: '/api/v1/nasub/pool-names', method: 'get' }
  )
}

// ---- 结账 / 审计 ----

/**
 * Download one supplier's period statement as CSV: the route sits behind the
 * JWT middleware, and window.open cannot carry the Authorization header, so
 * this fetches with the same header the shared client sends and hands back
 * the blob for the caller to save.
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

// ---- 操作日志（后台） ----

/** One operation-log row (backend audit.Row): who did what to which data. */
export interface AuditLogRow {
  id: number
  actor_id: number
  actor_name: string
  /** 动作名（channel.create / pool.test / http.post…）。 */
  action: string
  /** 目标类型（channel/pool/…；http 降级行记 route）。 */
  target: string
  target_id: string
  success: boolean
  /** 附加信息：http_method/http_route/http_status/query/ip/latency_ms + 业务字段。 */
  detail: Record<string, unknown> | null
  created_at: string
}

/** 操作日志: server-paged, all filters optional（后端 audit.Page）。 */
export function listAuditLogs(params: Record<string, unknown>) {
  return request<ApiResponse<PageResult<AuditLogRow>>>(
    { url: '/api/v1/nasub/auditlogs', method: 'get', params }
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

// ---- 模板 ----

/** 模板的 new-api 透传基线：上号请求 extra 逐字段覆盖，缺的由模板补底。
 *  other 的语义随类型（Azure=API 版本、Vertex=部署地区）；JSON 字段
 *  （modelMapping 等）的内容须是 JSON 对象。 */
export interface TemplateExtra {
  other?: string
  modelMapping?: string
  statusCodeMapping?: string
  headerOverride?: string
  paramOverride?: string
  autoBan?: boolean
  tag?: string
  openaiOrganization?: string
  /** RPM 基线：渠道未启用时由服务端垫底进渠道 setting。 */
  rpmLimit?: number
  rpmRampMinutes?: number
}

export interface TemplateItem {
  id: number
  name: string
  /** 绑定的渠道分组 id（0 = 未绑定的存量行，编辑时补选一次）。 */
  groupId: number
  /** 所绑渠道分组名（分组已删为空串）。 */
  channelGroupName: string
  /** 渠道类型 = 所绑分组的类型（落库的派生快照，仅展示）。 */
  channelType: number
  baseUrl: string
  models: string
  groupName: string
  poolId: number
  poolName: string
  priority: number
  weight: number
  enabled: boolean
  extra?: TemplateExtra
  /** 出口代理已配置（地址不回显）。 */
  hasProxy?: boolean
}

export interface TemplateControl {
  name: string
  /** 绑定的渠道分组：模型范围与渠道类型都随分组；绑定创建后锁定不可换。 */
  groupId: number
  baseUrl: string
  models: string
  groupName: string
  poolId: number
  priority: number
  weight: number
  extra?: TemplateExtra
  /** 出口代理 socks5:// 地址：编辑时留空保持原值，proxyClear 才清除。 */
  proxyUrl?: string
  proxyClear?: boolean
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

/** 站点远端 new-api 的分组列表（模板表单的分组下拉数据源）。 */
export function listPoolGroups(poolId: number) {
  return request<ApiResponse<string[]>>({ url: `/api/v1/nasub/pools/${poolId}/groups`, method: 'get' })
}

// ---- 可选模型（按供应商类型） ----

/** One supplier type's selectable-model whitelist row; models is comma-joined. */
export interface TypeModelsItem {
  channelType: number
  models: string
}

/** 已配置的类型清单（未配置的类型不在列表中 = 不限制）。 */
export function listTypeModels() {
  return request<ApiResponse<TypeModelsItem[]>>({ url: '/api/v1/nasub/type-models', method: 'get' })
}

/** 保存一个类型的模型清单；models 为空即解除限制（该类型恢复自由填写）；需 proof。 */
export function saveTypeModels(channelType: number, data: { models: string }, proof: string) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/type-models/${channelType}`, method: 'put', data,
    headers: { 'X-NaSub-Proof': proof }
  })
}

// ---- 渠道分组（渠道类型归组共用折扣 + 可用模型范围 + 启停） ----

/** One channel group（channelType 为本分组的渠道类型；models 逗号分隔，空 = 不限制）。 */
export interface ChannelGroupItem {
  id: number
  name: string
  /** 本分组的渠道类型（new-api 渠道号），一个类型只属一个分组。 */
  channelType: number
  /** 分组结算折扣：应付 = 面额消耗 × 折扣（1 = 按面额）。 */
  settleRate: number
  models: string
  /** 停用的分组视同未分组：折扣面价 1、模型可选按类型白名单。 */
  enabled: boolean
}

/** 渠道分组清单（无分页，分组数 ≤ 类型数）。 */
export function listChannelGroups() {
  return request<ApiResponse<ChannelGroupItem[]>>({ url: '/api/v1/nasub/channel-groups', method: 'get' })
}

/** 新建分组；需 proof。改折扣/范围只影响下一张账。 */
export function createChannelGroup(data: { name: string; channelType: number; settleRate: number; models: string }, proof: string) {
  return request<ApiResponse<unknown>>({
    url: '/api/v1/nasub/channel-groups', method: 'post', data,
    headers: { 'X-NaSub-Proof': proof }
  })
}

/** 保存分组；需 proof。 */
export function updateChannelGroup(id: number, data: { name: string; channelType: number; settleRate: number; models: string }, proof: string) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/channel-groups/${id}`, method: 'put', data,
    headers: { 'X-NaSub-Proof': proof }
  })
}

/** 快捷启停分组；需 proof。 */
export function setChannelGroupStatus(id: number, enabled: boolean, proof: string) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/channel-groups/${id}/status`, method: 'put', data: { enabled },
    headers: { 'X-NaSub-Proof': proof }
  })
}

/** 删除分组：组内类型回到未分组态（折扣面价 1、模型可选按类型白名单）；需 proof。 */
export function deleteChannelGroup(id: number, proof: string) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/channel-groups/${id}`, method: 'delete',
    headers: { 'X-NaSub-Proof': proof }
  })
}

// ---- 平台数据看板（首页，缓存数据包） ----

/** 一个小时×模型的消耗切片：分布图的堆叠单元，金额按站点额度单位换算成美元。 */
export interface BoardModelHour {
  hour: number
  model: string
  count: number
  tokens: number
  quota_usd: number
}

/** 一个站点的看板切片：24h 指标卡数字 + 实时 rpm/tpm + 分布序列（小时 24h /
 *  日历天 29 天，周粒度由前端从天序列再聚合）。up=false 的站点是拉取失败的；
 *  stale=true 表示保留的是上一轮旧值。 */
export interface BoardSite {
  pool_id: number
  name: string
  up: boolean
  stale: boolean
  requests: number
  tokens: number
  quota_usd: number
  rpm: number
  tpm: number
  online_accounts: number
  series: BoardModelHour[]
  daily: BoardModelHour[]
}

/** 全平台（在线站点）合计，服务端已算好。 */
export interface BoardTotals {
  requests: number
  tokens: number
  quota_usd: number
  rpm: number
  tpm: number
  online_accounts: number
}

/** worker 维护的缓存数据包；generated_at 是内容版本——只在数据变化时移动。 */
export interface BoardPackage {
  generated_at: number
  window_hours: number
  sites: BoardSite[]
  totals: BoardTotals
}

export interface BoardEnvelope {
  generated_at: number
  unchanged: boolean
  /** 服务端按缓存行心跳判断的写入侧存活状态（时钟以服务端为准，不受客户端时差影响）。 */
  worker_stale: boolean
  package: BoardPackage | null
}

/** 读看板缓存包：version 与服务端 generated_at 相同则只回 unchanged（不带载荷）。 */
export function getBoard(version?: number) {
  return request<ApiResponse<BoardEnvelope>>({
    url: '/api/v1/nasub/board', method: 'get', params: version ? { version } : undefined
  })
}
