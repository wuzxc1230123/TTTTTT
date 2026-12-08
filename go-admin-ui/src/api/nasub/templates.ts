/**
 * <域> endpoints —— 从 api/nasub/index.ts 按域拆出（barrel 保持原导入路径）。
 */
import request from '@/utils/request'
import type { ApiResponse } from '@/types/api'

// ---- 模板 ----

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

/** 停用的对象：渠道分组（模板绑定集合里含它的全部模板）或单个模板。 */
export type DisableKind = 'group' | 'template'

/** 一次停用确认里的一个对象，带页面上的显示名。 */
export interface DisableTarget {
  kind: DisableKind
  id: number
  name: string
}

/** 停用分组/模板的影响面（停用前弹窗的预览）：channels 是名下仍在跑的
 *  渠道数——远端启用且站点上还挂着；pools 它们投放到的站点数；supplies /
 *  owners 涉及的批次数与供应商数；managed 是其中所在站点会拒绝自助停用的
 *  渠道数（登录凭据接入：远端策略不允许）。 */
export interface DisableImpact {
  channels: number
  pools: number
  supplies: number
  owners: number
  managed: number
}

/** 一次级联停用做了多少：落成停用意图的渠道数与涉及的站点、批次。 */
export interface DisableDone {
  channels: number
  pools: number
  supplies: number
}

/** 停用影响面预览（只读）。 */
export function getDisableImpact(kind: DisableKind, id: number) {
  return request<ApiResponse<DisableImpact>>({
    url: `/api/v1/nasub/disable-impact/${kind}/${id}`, method: 'get'
  })
}

/** 确认后级联停用：把分组/模板名下仍在跑的渠道落成停用意图，站点由推送
 *  服务收敛；审计留痕。停用本身不自动级联——不调它就是维持现状。 */
export function runDisableCascade(kind: DisableKind, id: number) {
  return request<ApiResponse<DisableDone>>({
    url: `/api/v1/nasub/disable-cascade/${kind}/${id}`, method: 'post'
  })
}
