import axios from 'axios'

import request from '@/utils/request'
import { useUserStore } from '@/stores/user'
import { getToken } from '@/utils/auth'
import type { ApiResponse, PageResult } from '@/types/api'
// 供应商版站点回填的上架状态结构（私有 fork 格式）归 channelStatus.ts 所有；
// 这里只作类型引用（type-only，无运行时环）。
import type { SupplierPublication } from '@/constants/channelStatus'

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

export function addPool(data: PoolControl) {
  return request<ApiResponse<{ id: number }>>({
    url: '/api/v1/nasub/pools', method: 'post', data
  })
}

export function updatePool(id: number, data: PoolControl) {
  return request<ApiResponse<unknown>>({
    url: '/api/v1/nasub/pools/' + id, method: 'put', data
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
  /** 总消耗（美元）= 名下渠道用量读数合计×额度单价（含软删，对账单「全周期已用」同源）；总代行 = 家族合计。 */
  usedUsd: number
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

/** 供应商账号启停（管理面）：翻 sys_user.status——框架登录按 status='2' 过滤，
 *  停用即登录被拒；已签发的旧 JWT 由后端工作台路由的 ActiveGuard 拦下。 */
export function setSupplierStatus(id: number, enabled: boolean) {
  return request<ApiResponse<unknown>>({ url: `/api/v1/nasub/users/${id}/status`, method: 'post', data: { enabled }})
}

/** 总代启停自己的子供应商（工作台面）；停用即登录被拒。 */
export function setSubSupplierStatus(id: number, enabled: boolean) {
  return request<ApiResponse<unknown>>({ url: `/api/v1/nasub/portal/subs/${id}/status`, method: 'post', data: { enabled }})
}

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
  /** 该 (申请人, 分组) 当前的生效折扣（自己最新通过的申请 > 总代家族折扣 > 分组折扣 > 1）。 */
  effectiveRate: number
  reason: string
  /** 1 待审批 / 2 已通过 / 3 已驳回 / 4 已作废。 */
  status: number
  /** 行的来路：1 供应商申请 / 2 管理员直调。 */
  source?: number
  /** 审批/作废备注：驳回理由、分组调价作废、管理员撤销。 */
  reviewNote?: string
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

// ---- 折扣申请（特殊折扣：按渠道分组申请，管理员审批） ----

/** 折扣申请列表（后台全量）：状态/分组/账号筛选。 */
export function listRateApplies(params?: {
  status?: number; username?: string; group_id?: number; pageIndex?: number; pageSize?: number
}) {
  return request<ApiResponse<PageResult<RateApplyView>>>({ url: '/api/v1/nasub/rate-applies', method: 'get', params })
}

/** 审批：action = approve | reject；note 为审批备注（驳回理由）。 */
export function reviewRateApply(id: number, action: 'approve' | 'reject', note?: string) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/rate-applies/${id}/review`, method: 'post',
    data: { action, note: note || undefined }
  })
}

/** 折扣弹窗的一行（供应商管理页）：一个启用分组在该用户身上的折扣全景。
 *  rate 是当前实际计价的生效折扣（自己最新通过的申请 > 总代家族折扣 >
 *  分组折扣 > 1，与账单同规则）；source 标明来路——0 按分组价 / 1 供应
 *  商申请 / 2 管理员设定 / 3 总代家族（此时「恢复分组价」动不了这条折扣，
 *  要在总代身上操作）。 */
export interface UserRateGroupRow {
  groupId: number
  groupName: string
  /** 分组的渠道类型（new-api 渠道号，展示标签用）。 */
  channelType: number
  /** 分组折扣（渠道分组页配置）。 */
  refRate: number
  /** 当前生效折扣。 */
  rate: number
  /** 0 分组价 / 1 供应商申请 / 2 管理员设定 / 3 总代家族。 */
  source: number
  pending: boolean
  /** 该用户待审批申请的折扣（最新一条；pending 时有效）。 */
  pendingRate?: number
  /** 最新通过行（自己名下）的说明与时间，给操作者留上下文。 */
  applyReason?: string
  applyAt?: number
}

/** 用户折扣视图分页查询参数：groupId 收窄到单个启用分组（缺省 = 全部）。 */
export interface UserRatesQuery {
  pageIndex?: number
  pageSize?: number
  groupId?: number
}

/** 用户折扣视图：启用分组一行一条，服务端分页（管理员按用户查看）。 */
export function getUserRates(id: number, params?: UserRatesQuery) {
  return request<ApiResponse<{ list: UserRateGroupRow[]; count: number; pageIndex: number; pageSize: number }>>({
    url: `/api/v1/nasub/users/${id}/rates`, method: 'get', params
  })
}

/** 设定用户折扣（管理员直调）：落一条已通过记录，自下一张账单起生效。 */
export function setUserRate(id: number, data: { groupId: number; rate: number; note?: string }) {
  return request<ApiResponse<unknown>>({ url: `/api/v1/nasub/users/${id}/rates`, method: 'put', data })
}

/** 恢复用户分组价：作废该 (用户,分组) 全部已通过记录，回落分组折扣。 */
export function resetUserRate(id: number, groupId: number) {
  return request<ApiResponse<unknown>>({ url: `/api/v1/nasub/users/${id}/rates/${groupId}`, method: 'delete' })
}

/** 折扣信息的一行（工作台）：名下启用中渠道（经模板绑定）挂着的启用分组。
 *  rate 是当前实际计价的生效折扣（自己的最新通过申请 > 总代家族折扣 >
 *  分组折扣，与账单同规则）；无特殊折扣时 rate = refRate。pending：该分组
 *  还有待审批的申请——通过前账单仍按 rate 走，pendingRate 是那条申请的
 *  折扣（最新一条），展示在待审批标记旁。 */
export interface RateGroupRow {
  groupId: number
  groupName: string
  /** 分组的渠道类型（new-api 渠道号，展示标签用）。 */
  channelType: number
  /** 分组折扣（渠道分组页配置）。 */
  refRate: number
  /** 当前生效折扣。 */
  rate: number
  pending: boolean
  /** 待审批申请的折扣（最新一条；pending 时有效）。 */
  pendingRate?: number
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
  /** 远端回填的杂项 JSON（status_reason 状态原因、supplier_publication 上架状态在其中）。 */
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
  /** 所属上传主表行 id（0/缺省 = 老路径无批次）。 */
  supply_id?: number
  /** 上号冻结的模型清单（请求模型 ∩ 命中模板模型的交集）：写入一次，
   *  编辑/同步都不改——「上传了哪些模型」的权威口径。存量行可能为空
   *  （后端已回退 spec.models）。 */
  uploaded_models?: string
  /** 最近一次同步落库的模型现值（merged 口径，spec 优先）；空 = 从未同步。 */
  synced_models?: string
  /** 批次主表的修改弹窗回填配置（提交表单原样：模型清单/模型映射/出口
   *  代理/RPM；密钥不落库所以没有密钥）。模型映射 · RPM · 代理 的预填
   *  优先取它，spec 冻结值兜底。 */
  supply_config?: {
    models: string
    model_mapping: string
    proxy?: string
    rpm_limit: number
    rpm_ramp_minutes: number
  } | null
  other?: string
  settings?: string
  openai_organization?: string
  base_url?: string
  /** 多密钥渠道的按 key 禁用原因（key 索引 → 报错，远端同步而来）。 */
  channel_info?: { multi_key_size?: number; multi_key_disabled_reason?: Record<string, string> }
}

export interface ChannelTypeView {
  type: number
  template_id: number
  template_name: string
  /** Admin side only: the template's upstream address never reaches suppliers. */
  base_url?: string
  /** 模板的模型清单：已按「类型级停用名单 + 该绑定分组的范围」摘除（与后
   *  端匹配定型 matchClaims 同口径）——同一模板在不同分组下行 models 随口
   *  径收窄，停用/越界模型不再进上号候选。 */
  models: string
  pool_id: number
  group: string
  /** 模板绑定的渠道分组（nasub_channel_group）id 与名称：上传页
   *  「分类→分组→模型」级联用，同分组的模板共享结算折扣与模型范围。
   *  0/缺省 = 未绑定分组的存量模板（不出现在分组级联里）。 */
  group_id?: number
  group_name?: string
  /** 分组启停（nasub_channel_group.enabled）：行按绑定分组全量下发（查看
   *  弹窗解析分组名等显示侧要用），上传级联按它过滤——停用分组在上号页
   *  不可见亦不可选（提交侧 createMatched 的 enabled 校验同口径）。缺省
   *  视为启用。 */
  group_enabled?: boolean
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

/** 上传主表（批次）的子表汇总：主表的已用/已结/待结（美元），渠道列表按
 *  批次展示。已用 = 名下渠道（含软删）消耗实时汇总（快照口径，worker 至多
 *  落后一个刷新轮）；已结 = 主表落库列（结账动作回写，子表渠道只记消耗，
 *  不在渠道侧聚合）；待结 = 已用 − 已结（读时计算，负残差截 0）。 */
export interface SupplyRollup {
  id: number
  label: string
  type: number
  models: string
  key_count: number
  channels: number
  used: number
  settlement: number
  pending: number
}

/** 渠道列表页：useTable 只读 list/count，面板另读 usage（消耗汇总）与
 *  supplies（本页渠道挂的上传批次汇总）。 */
export interface ChannelsPage {
  list: ChannelItem[]
  count: number
  pageIndex?: number
  pageSize?: number
  usage?: ChannelsUsageSummary
  supplies?: SupplyRollup[]
}

/** 一条子表渠道的同步问题（主表「同步错误」列，后端每渠道一条，封顶
 *  20 条，总数在 sync_error_count）。与同步链路同源：推送未收敛
 *  （push_state/error）、远端上架状态非 published（publication =
 *  supplier_publication 原样，config_invalid 等的文案复用渠道状态列那套）、
 *  站点自动禁用（auto_disabled + reason）。error 对供应商不下发。 */
export interface SupplySyncError {
  channel_id: number
  name: string
  push_state?: 'failed' | 'partial' | 'pushing'
  error?: string
  /** 系统自己的处置提示（创建失败 = 密钥未落库须重新提交）：供应商可见，
   *  与 error（站点原话，仅管理员）不同一条防线。 */
  hint?: string
  publication?: SupplierPublication
  auto_disabled?: boolean
  reason?: string
}

/** 上传主表（批次）行：一次上号提交的配置 + 子表渠道汇总（金额口径同
 *  SupplyRollup），管理端「渠道管理」页的主表视图。status 是批次意向
 *  状态（1 启用 / 2 停用）：先改主表，子表渠道由推送服务级联收敛。
 *  names 是子表渠道的实际名称（站点回传的推送名）。group_id/multi_key_mode/
 *  proxy、rpm_* 系列、extra 是修改弹窗的回填源（提交时表单原样；密钥不落库没有
 *  回填，extra 对供应商剥 base_url）。 */
export interface SupplyRow extends SupplyRollup {
  names: string[]
  group_id?: number
  mode: string
  multi_key_mode?: string
  proxy?: string
  rpm_limit?: number
  rpm_ramp_minutes?: number
  extra?: Record<string, unknown>
  status: number
  /** 子表渠道按状态计数（不含软删；键为状态号 1 启用 / 2 停用 / 3 自动禁用，
   *  JSON 里是字符串键）：明细弹窗汇总条的「状态统计」读它；后端汇总失败时
   *  缺省——不显示该项而非显示 0。 */
  status_counts?: Record<string, number>
  /** 子表渠道的同步问题汇总（同步错误列）：有问题的渠道每渠道一条，
   *  后端封顶 20 条；无问题批次缺省（显示 —）。 */
  sync_errors?: SupplySyncError[]
  /** 未封顶的问题渠道总数：标签计数读它，缺省回退 sync_errors.length。 */
  sync_error_count?: number
  created_time: number
  owner?: { user_id: number; username: string; admin_id: number; admin_username: string }
}

/** 上传主表（批次）列表（服务端分页）；子表渠道明细用 listChannels 带
 *  supply_id 取。 */
export function listSupplies(params?: Record<string, unknown>) {
  return request<ApiResponse<{ list: SupplyRow[]; count: number; pageIndex?: number; pageSize?: number }>>({
    url: '/api/v1/nasub/supplies', method: 'get', params
  })
}

/** 同步异常台账一行：一个问题实例（指纹去重，复现只涨次数）。快照列
 *  （批次/渠道/标识/分组/站点/归属人）在发现时刻定格；类别是类型的粗
 *  分组（后端按 kind 派生，billing/config/lifecycle），证据 JSON 只留在
 *  后端台账（detail 列），接口不再下发。 */
export interface ChannelAnomalyRow {
  id: number
  channel_id: number
  pool_id: number
  pool_name: string
  /** quota_drop（消耗变少）/ models_mismatch（站点模型超出配置）/ remote_deleted（远端已删）。 */
  kind: string
  /** 类别（后端按 kind 派生）：billing 账务 / config 配置 / lifecycle 生命周期；未知 kind 缺省。 */
  category?: string
  /** 批次名称（主表 label，读侧按渠道挂的批次现解析；批次行没了退空串）。 */
  supply_label: string
  channel_name: string
  channel_label: string
  group_name: string
  owner_user_id: number
  owner_name: string
  occurrences: number
  first_seen_at: number
  last_seen_at: number
}

/** 同步异常台账（服务端分页）：同步轮检测出的「不能对」的问题清单。四个
 *  筛选：时间范围（最近复现，unix 秒含端点）、异常类型、批次名称、渠道
 *  名称；category 为类型的粗分组（页面按 kind 分组呈现，亦可直传）。 */
export function listChannelAnomalies(params?: Record<string, unknown>) {
  return request<ApiResponse<{ list: ChannelAnomalyRow[]; count: number; pageIndex?: number; pageSize?: number }>>({
    url: '/api/v1/nasub/channel-anomalies', method: 'get', params
  })
}

/** 批次启停：主表意图先行（同事务级联子表渠道的 want_status 与投放脏
 *  标志），推送由 worker 收敛；返回受影响的渠道数。 */
export function setSupplyStatus(id: number, status: number) {
  return request<ApiResponse<{ channels: number }>>({
    url: `/api/v1/nasub/supplies/${id}/status`, method: 'post',
    data: { status }
  })
}

/** 失联渠道：批次 status、渠道 want_status 与远端实际（快照）未收敛的
 *  渠道——推送收敛管道的对账页，一切正常时为空。 */
export interface LostChannel {
  id: number
  name: string
  label: string
  supply_id: number
  supply_label: string
  supply_status: number
  want_status: number
  remote_status: number
  push_state: string
  pool_names: string
  attempts: number
  last_error: string
  updated_time: number
  /** 失联来源：push_pending / external / auto_disabled / batch_diverged / unknown */
  lost_source: string
  external_by?: string
  external_what?: string
  external_at?: number
}

export function listLostSync() {
  return request<ApiResponse<{ list: LostChannel[]; count: number; truncated?: boolean }>>({
    url: '/api/v1/nasub/channels/lost-sync', method: 'get'
  })
}

/** 采纳站点现状（失联渠道页「以站点为准」）：want 改为远端快照实值，状态旗与外部归因清空。 */
export function adoptRemoteChannel(id: number) {
  return request<ApiResponse<null>>({
    url: `/api/v1/nasub/channels/${id}/adopt-remote`, method: 'post'
  })
}

/** 以本系统为准（失联渠道页）：want 不动，投放重新置脏，worker 把站点拉回意图。 */
export function reassertChannelStatus(id: number) {
  return request<ApiResponse<null>>({
    url: `/api/v1/nasub/channels/${id}/reassert`, method: 'post'
  })
}

/** 全量复刻任务台账：一次性批量回读全部站点的渠道实况，同一时刻一个任务。 */
export interface ResyncJob {
  id: number
  state: 'running' | 'done' | 'failed'
  pools: number
  pages: number
  done_pages: number
  failed_pages: number
  skipped_pages: number
  refreshed: number
  error: string
  /** 本轮清点出的站点孤儿明细（[{pool_id,id,name}] 的 JSON 串，空 = 无）。 */
  orphans?: string
  orphan_count?: number
  requested_by_name: string
  started_at: number
  finished_at: number
}

/** 触发全量复刻（仅全部数据管理员；进行中返回 409）。 */
export function startResync() {
  return request<ApiResponse<{ job: ResyncJob }>>({
    url: '/api/v1/nasub/channels/resync', method: 'post'
  })
}

/** 最近一次全量复刻的台账（无任务时 job 为 null）。 */
export function getResyncStatus() {
  return request<ApiResponse<{ job: ResyncJob | null }>>({
    url: '/api/v1/nasub/channels/resync', method: 'get'
  })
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

/** 上号（按渠道分组匹配）：校验后在请求内同步推送并落库，返回本地 id、
 *  批次行 supply_id（主表）与逐命中回执 matches；标识留空时后端自动生成
 *  （label 回显）。单模板上号（传 template_id）已下线，后端直接 400。
 *  replayed=true：本次是同 request_id 的重复提交（重试），没有新建渠道，
 *  ids/label 是原批次的、matches 缺省——调用方如实提示，别当成提交了 0 个。 */
export function addChannel(data: Record<string, unknown>) {
  return request<ApiResponse<{ ids: number[]; label?: string;
    supply_id?: number; matches?: ChannelMatchOutcome[]; replayed?: boolean }>>({
    url: '/api/v1/nasub/channels', method: 'post', data,
    // 提交在请求内同步推送外部站点：批量多模板多站点轻松超全局 10s——
    // 后端实际成功落库，前端却报超时，用户重试只会收到"回放"弹窗。
    // 与 testChannel 同口径放宽（服务端最长 90s）。
    timeout: 100000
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

export function setChannelStatus(id: number, status: number) {
  return request<ApiResponse<{ pending_pools?: number[] }>>({
    url: '/api/v1/nasub/channels/' + id + '/status', method: 'post', data: { status }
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
    }
  })
}

export function retryPlacement(id: number, poolId: number) {
  return request<ApiResponse<unknown>>({ url: `/api/v1/nasub/channels/${id}/placements/${poolId}/retry`, method: 'post' })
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
  /** 结账明细（冻结，可回溯）：结清的批次账单 / 存量渠道账单 / 旧冻结明细。 */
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

// ---- 请求日志（供货管理 · 后台专用；工作台走 /portal 前缀的同一份） ----

/** 请求日志明细行（backend requestlog.LogRow）：一条有归属的消费日志，
 *  行上带着它所属批次（标识 / 渠道分组）与请求发生时的归属人。 */
export interface RequestLogRow {
  pool_id: number
  /** 站点自己的日志 id（无 id 的站点是负数的内容哈希）。 */
  log_id: number
  /** 请求时间（unix 秒）。 */
  created_at: number
  /** new-api 的日志类型；同步只落消费日志，所以恒为 2。 */
  type: number
  model_name: string
  prompt_tokens: number
  completion_tokens: number
  quota: number
  used: number
  /** 耗时（秒）。 */
  use_time: number
  channel_id: number
  /** 渠道的推送名（渠道删了也带着）。 */
  channel_name: string
  /** 行所属批次与它的渠道分组（批次删了标识留空）。 */
  supply_id: number
  supply_label: string
  group_name: string
  /** 请求发生时的归属人（归属后来挪过也以当时为准）。 */
  owner_user_id: number
  owner_name: string
}

/** 续页游标 = 上一页最后一行的排序键，原样带回。 */
export interface RequestLogCursor {
  created_at: number
  log_id: number
  pool_id: number
}

/** 明细一页：时间倒序；next 为下一页游标（null = 没有了）。不提供总数。 */
export interface RequestLogPage {
  list: RequestLogRow[]
  next: RequestLogCursor | null
}

/** 请求日志明细：start/end 必填（unix 秒），单次最多 15 天；supply_id 缺省
 *  = 可见集内全部批次（页面平铺读），给了就只看该批次；另有 label（批次
 *  标识模糊）筛选。没有归属人参数——后台全可见集、工作台「自己 + 子供应
 *  商」都由服务端写死；续页带游标三项。 */
export function listRequestLogs(params: Record<string, unknown>) {
  return request<ApiResponse<RequestLogPage>>(
    { url: '/api/v1/nasub/request-logs', method: 'get', params }
  )
}

/** 供应商工作台 · 我的请求日志明细：同上，可见集写死为调用者的家族（自己 + 子供应商）。 */
export function listOwnRequestLogs(params: Record<string, unknown>) {
  return request<ApiResponse<RequestLogPage>>(
    { url: '/api/v1/nasub/portal/request-logs', method: 'get', params }
  )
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
  /** 绑定的渠道分组 id 集合（可多个、同类型；空数组 = 未绑定的存量行）。 */
  groupIds: number[]
  /** 所绑渠道分组名（按 groupIds 顺序一一对应；分组已删为空串）。 */
  channelGroupNames: string[]
  /** 渠道类型 = 绑定集合的公共类型（落库的派生快照，仅展示）。 */
  channelType: number
  baseUrl: string
  models: string
  /** 远端 new-api 分组（可多个，逗号分隔，随渠道推送）。 */
  groupName: string
  poolId: number
  poolName: string
  /** 绑定站点的启停现状（accept_new）：false = 站点已停收新渠道——模板
   *  仍列出（管理面看得见受影响面）但已不可被上号选中，列表据此标记。 */
  poolAcceptNew?: boolean
  /** 绑定站点的连接故障原因（空 = 可用；非空即站点连接不可用）。 */
  poolReason?: string
  priority: number
  weight: number
  enabled: boolean
  extra?: TemplateExtra
  /** 出口代理已配置（地址不回显）。 */
  hasProxy?: boolean
}

export interface TemplateControl {
  name: string
  /** 绑定的渠道分组集合（可多个、同类型）：模型范围与渠道类型都随绑定，编辑可增删。 */
  groupIds: number[]
  baseUrl: string
  models: string
  /** 远端 new-api 分组（可多个，逗号分隔提交）。 */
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

export function addTemplate(data: TemplateControl) {
  return request<ApiResponse<{ id: number }>>({
    url: '/api/v1/nasub/templates', method: 'post', data
  })
}

export function updateTemplate(id: number, data: TemplateControl) {
  return request<ApiResponse<unknown>>({
    url: '/api/v1/nasub/templates/' + id, method: 'put', data
  })
}

export function setTemplateStatus(id: number, enabled: boolean) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/templates/${id}/status`, method: 'put', data: { enabled }
  })
}

/** 站点远端 new-api 的分组列表（模板表单的分组下拉数据源）。 */
export function listPoolGroups(poolId: number) {
  return request<ApiResponse<string[]>>({ url: `/api/v1/nasub/pools/${poolId}/groups`, method: 'get' })
}

// ---- 可选模型（按供应商类型） ----

/** One supplier type's selectable-model whitelist row; models/disabled are comma-joined. */
export interface TypeModelsItem {
  channelType: number
  models: string
  /** 停用中的模型（models 的子集）：清单不删除，停用即退出可选范围。 */
  disabled: string
}

/** 已配置的类型清单（未配置的类型不在列表中 = 不限制）。 */
export function listTypeModels() {
  return request<ApiResponse<TypeModelsItem[]>>({ url: '/api/v1/nasub/type-models', method: 'get' })
}

/** 保存一个类型的模型全量清单与停用名单（不提供删除）。 */
export function saveTypeModels(channelType: number, data: { models: string; disabled: string }) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/type-models/${channelType}`, method: 'put', data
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

/** 新建分组。改折扣/范围只影响下一张账。 */
export function createChannelGroup(data: { name: string; channelType: number; settleRate: number; models: string }) {
  return request<ApiResponse<unknown>>({
    url: '/api/v1/nasub/channel-groups', method: 'post', data
  })
}

/** 保存分组。 */
export function updateChannelGroup(id: number, data: { name: string; channelType: number; settleRate: number; models: string }) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/channel-groups/${id}`, method: 'put', data
  })
}

/** 快捷启停分组。 */
export function setChannelGroupStatus(id: number, enabled: boolean) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/channel-groups/${id}/status`, method: 'put', data: { enabled }
  })
}

/** 删除分组：组内类型回到未分组态（折扣面价 1、模型可选按类型白名单）。 */
export function deleteChannelGroup(id: number) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/channel-groups/${id}`, method: 'delete'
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

// ---- 代理池（供货管理：出口代理集中管理 + 后台心跳保状态） ----

/** 代理池一行：协议 http/https/socks5/socks5h（与出口代理机制同规则）。
 *  凭据不回显——hasAuth 只标记有无；status 由后台心跳维护（0 未检测 /
 *  1 可用 / 2 不可用），页面只读，lastCheckAt 为 0 表示从未检测。 */
export interface ProxyPoolItem {
  id: number
  label: string
  scheme: string
  host: string
  hasAuth: boolean
  status: number
  latencyMs: number
  failCount: number
  lastCheckAt: number
  lastError: string
  createBy: number
  createdAt: number
}

/** 批量入库的一条代理：前端把「备注输入框 + 多行地址」解析成结构（备注
 *  对整批复用），后端再校验并按 host:port 去重。 */
export interface ProxyPoolAddItem {
  label?: string
  url: string
}

/** 入库结果：added 条落库；skipped 逐条带原因（格式非法 / 本批重复 / 已在池中）。 */
export interface ProxyPoolAddResult {
  added: number
  skipped: { url: string; reason: string }[]
}

/** 代理池列表（服务端分页）；status 过滤取 alive / dead / unknown。 */
export function listProxyPool(params?: Record<string, unknown>) {
  return request<ApiResponse<{ list: ProxyPoolItem[]; count: number; pageIndex?: number; pageSize?: number }>>({
    url: '/api/v1/nasub/proxy-pool', method: 'get', params
  })
}

/** 批量入库：逐条校验 + 去重，成功后服务端唤醒心跳立即探测。 */
export function addProxyPool(items: ProxyPoolAddItem[]) {
  return request<ApiResponse<ProxyPoolAddResult>>({
    url: '/api/v1/nasub/proxy-pool', method: 'post',
    data: { items }
  })
}

/** 删除一条代理（硬删，审计留档）。引用它的渠道立即迁到池内可用代理
 *  （删除即更换，与心跳判死同一机制），返回迁移条数；池内没有可用替补
 *  时引用渠道的代理重置为空（改为直连），返回清空条数。 */
export function deleteProxyPool(id: number) {
  return request<ApiResponse<{ migrated: number; cleared: number }>>({
    url: `/api/v1/nasub/proxy-pool/${id}`, method: 'delete'
  })
}

// ---- 播报（「配置与运维 · 播报管理」+ 导航栏播报条）----

/** 一行播报：导航栏下方的播报条按 id 倒序轮播（最新在前），enabled=false 即撤下。 */
export interface BroadcastItem {
  id: number
  title: string
  content: string
  enabled: boolean
  /** unix 秒 */
  createdAt: number
}

/** 播报管理列表（服务端分页，含停用）；keyword 对标题/正文模糊匹配，status 取 enabled / disabled。 */
export function listBroadcasts(params?: { keyword?: string; status?: string; pageIndex?: number; pageSize?: number }) {
  return request<ApiResponse<{ list: BroadcastItem[]; count: number }>>({
    url: '/api/v1/nasub/broadcasts', method: 'get', params
  })
}

/** 生效播报（播报条数据源，登录即可调）：启用的全部，倒序，截前 50 条。 */
export function listActiveBroadcasts() {
  return request<ApiResponse<{ list: BroadcastItem[] }>>({
    url: '/api/v1/nasub/broadcasts/active', method: 'get'
  })
}

/** 发布播报：标题必填（≤64 字），正文可选（≤255 字）；发布即进播报条队首。 */
export function addBroadcast(data: { title: string; content?: string }) {
  return request<ApiResponse<BroadcastItem>>({
    url: '/api/v1/nasub/broadcasts', method: 'post', data
  })
}

/** 修改播报的标题与正文（启停走 setStatus）。 */
export function updateBroadcast(id: number, data: { title: string; content?: string }) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/broadcasts/${id}`, method: 'put', data
  })
}

/** 启停：停用立即从播报条撤下；启用回到倒序队列原位。 */
export function setBroadcastStatus(id: number, enabled: boolean) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/broadcasts/${id}/status`, method: 'post', data: { enabled }
  })
}

/** 删除播报（软删，审计留档）；播报条下一轮取用即不再出现。 */
export function deleteBroadcast(id: number) {
  return request<ApiResponse<unknown>>({
    url: `/api/v1/nasub/broadcasts/${id}`, method: 'delete'
  })
}
