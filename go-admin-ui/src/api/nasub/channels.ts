/**
 * 渠道/批次/异常/失联/复刻 endpoints —— 从 api/nasub/index.ts 按域拆出。
 */
import request from '@/utils/request'
import type { ApiResponse } from '@/types/api'
import type { SupplierPublication } from '@/constants/channelStatus'

// ---- 渠道 ----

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
  /** 仍在跑上一把密钥的站点数与其中最早一条被留下的时刻（unix 秒）：带
   *  新密钥的修改没送到的站点——系统不保存密钥，事后补推补不上，处置只有
   *  重新提交。推送态收敛之后它也还在（状态列的旧钥胶囊读它）。 */
  stale_keys?: number
  stale_keys_since?: number
  /** 其中已被恢复轮停投的站点数（站点恢复后旧钥投放被停用，方案决策点 D3C）。 */
  stale_stopped?: number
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
 *  站点自动禁用（auto_disabled + reason）、仍在跑上一把密钥的站点
 *  （stale_keys/stale_keys_since）。error 对供应商不下发。 */
export interface SupplySyncError {
  channel_id: number
  name: string
  push_state?: 'failed' | 'partial' | 'pushing'
  error?: string
  /** 系统自己的处置提示（创建失败 = 密钥未落库须重新提交；换钥未送达 =
   *  旧钥仍在站点生效）：供应商可见，与 error（站点原话，仅管理员）不同
   *  一条防线。hint_code 是提示的名字（resubmit_key / stale_key），页面按
   *  名字翻译；没有名字的旧后端退回 hint 原文。 */
  hint?: string
  hint_code?: string
  stale_keys?: number
  stale_keys_since?: number
  stale_stopped?: number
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
  /** quota_drop（消耗变少）/ models_mismatch（站点模型超出配置）/ remote_deleted（远端已删）/ key_stale（换钥未送达）。 */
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
  /** 失联来源：push_pending / external / auto_disabled / batch_diverged /
   *  key_stale（换钥未送达）/ unknown */
  lost_source: string
  external_by?: string
  external_what?: string
  external_at?: number
  /** 仍在跑上一把密钥的站点数与最早被留下的时刻（unix 秒）：来源列的旧钥
   *  胶囊读它，与来源标签并存（已有来源的行分类不变）。 */
  stale_keys?: number
  stale_keys_since?: number
  /** 其中已被恢复轮停投的站点数（方案决策点 D3C）。 */
  stale_stopped?: number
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
 *  字段出现才改，显式空清除——表单恒回填现值，保存即无副作用）。
 *  应答的 key_pending_pools 是没收到这次新密钥的站点（只在带了密钥时下
 *  发）：补推的 patch 不带密钥字段，这些站点仍在跑旧钥，直到重新提交。 */
export function setChannelKey(
  id: number,
  key: string,
  extra: Record<string, unknown> | undefined,
  opts?: { models?: string; proxy?: string; rpm_limit?: number; rpm_ramp_minutes?: number }
) {
  return request<ApiResponse<{ pending_pools?: number[]; key_pending_pools?: number[] }>>({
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
